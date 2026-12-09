package provider

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"

	model "agent-acp.local/sdks/go/model"
	"agent-acp.local/sdks/go/runtime"
	"agentcommander/internal/acpprocessor"
	"agentcommander/internal/service"
	acp "github.com/coder/acp-go-sdk"
)

const promptSuggestionsKind = "prompt_suggestions_update"

func configureACPActivity(config *runtime.Config) {
	enabled := os.Getenv("AGENT_COMMANDER_ACP_SESSION_ACTIVITY") == "on"
	config.ChildSessions = enabled
	config.NoticeUpdates = enabled
	config.CompactionUpdates = enabled
}

// The public preview can carry bounded activity facts. Complete typed update
// properties and open values are addressable in the worker's scoped history.
func acpActivityEvent(update *acpprocessor.Update, source, cursor string) service.ConsoleEvent {
	a := update.Activity(source, cursor)
	if a.Kind == promptSuggestionsKind {
		a.Cursor = ""
		a.ItemCount, _ = promptSuggestionCount(update)
	}
	value := "[ACP " + a.Kind + "]"
	kind := "output"
	v := &update.Value
	block, _ := update.MessageContent()
	switch {
	case update.Disposition != "decoded":
		value += " " + update.Disposition + " update; see the scoped source."
	case block != nil && block.Text != nil:
		switch {
		case v.AgentMessageChunk != nil:
			kind, value = "text", block.Text.Text
		case v.UserMessageChunk != nil:
			kind, value = "user", block.Text.Text
		case v.AgentThoughtChunk != nil:
			kind, value = "thinking", block.Text.Text
		default:
			value += " " + block.Text.Text
		}
	case block != nil && a.ContentType != "":
		value = strings.TrimSpace("[ACP " + a.ContentType + "] " + a.MIMEType)
		var uri string
		switch {
		case block.Image != nil && block.Image.Uri != nil:
			uri = *block.Image.Uri
		case block.ResourceLink != nil:
			uri = block.ResourceLink.Uri
		case block.Resource != nil && block.Resource.Resource.TextResourceContents != nil:
			uri = block.Resource.Resource.TextResourceContents.Uri
		case block.Resource != nil && block.Resource.Resource.BlobResourceContents != nil:
			uri = block.Resource.Resource.BlobResourceContents.Uri
		}
		if uri != "" && len(uri) <= 512 && !strings.HasPrefix(strings.ToLower(uri), "data:") {
			value += " " + uri
		}
	case a.ItemCount != nil:
		value += fmt.Sprintf(" %d items", *a.ItemCount)
	case a.ModeID != "":
		value += " " + a.ModeID
	case a.Usage != nil:
		value += fmt.Sprintf(" %d / %d tokens", a.Usage.Used, a.Usage.Size)
	case v.SessionInfoUpdate != nil && v.SessionInfoUpdate.Title.Ptr() != nil:
		value += " " + *v.SessionInfoUpdate.Title.Ptr()
	case v.Notice != nil:
		value += " " + v.Notice.Title
	case v.SubagentUpdate != nil:
		value = "Provider child session"
	}
	return service.ConsoleEvent{Kind: kind, Text: previewText(value), ACP: a}
}

// typedUpdate returns the ACP update behind an SDK SessionUpdate or
// MessageContent observation. It prefers the attached original and otherwise
// rebuilds the update from the typed fields.
func typedUpdate(obs *model.Observation) (acpprocessor.Update, bool) {
	if obs.GetSessionUpdate() == nil && obs.GetContent() == nil {
		return acpprocessor.Update{}, false
	}
	if source := paramsSource(obs); source.GetType() == runtime.ACPUpdateParamsSource {
		if update, ok := acpprocessor.ExtensionUpdate(source); ok && update.Disposition == "decoded" {
			return update, true
		}
	}
	return acpprocessor.TypedUpdate(obs)
}

func typedObservation(obs *model.Observation) bool {
	return obs.GetSessionUpdate() != nil || obs.GetContent() != nil
}

// acpExtensionEvent renders an extension or a typed ACP session observation.
func acpExtensionEvent(obs *model.Observation, source string) service.ConsoleEvent {
	if update, ok := typedUpdate(obs); ok {
		return acpObservationActivity(&update, obs, source)
	}
	ext := obs.GetExtension()
	if event, ok := acpScopedActivity(obs, source); ok {
		return event
	}
	if source == "provider" && ext.GetType() == "codex.history.thread" {
		// Workspace paths and other thread properties belong in the selected
		// worker's source inspector. The shared conversation carries its link.
		return service.ConsoleEvent{Kind: "output", Text: "Codex thread details"}
	}
	// A permission with no actionable choice is a passive source record. Its
	// original options and tool arguments are only for the worker's inspector.
	if ext.GetType() == "acp.source_omitted" {
		return service.ConsoleEvent{Kind: "output", Text: "[Provider source exceeded its retention limit]"}
	}
	if ext.GetType() == "acp.permission_request" {
		return service.ConsoleEvent{Kind: "output", Text: "[Provider event: Permission request without an available choice]"}
	}
	if update, ok := acpprocessor.ExtensionUpdate(ext); ok {
		return acpObservationActivity(&update, obs, source)
	}
	if isUnparsedPromptSuggestion(ext) {
		return unparsedPromptSuggestion(source)
	}
	if ext.GetType() == "subagent_update" {
		return service.ConsoleEvent{Kind: "output", Text: "Provider child session",
			ACP: acpprocessor.Reference(source, obs.GetCursor(), "subagent_update", "")}
	}
	if source == "provider" && (promptMediaExtension(ext.GetType()) || (ext.GetMediaType() != "" &&
		ext.GetMediaType() != "application/json" && !strings.HasPrefix(ext.GetMediaType(), "text/"))) {
		return service.ConsoleEvent{Kind: "output", Text: historyAttachmentLabel}
	}
	if source == "provider" && len(ext.GetData()) <= maxConsoleEventBytes {
		if cleaned, ok := historyMediaPreview(ext.GetData()); ok {
			return service.ConsoleEvent{Kind: "output", Text: cleaned}
		}
	}
	return service.ConsoleEvent{Kind: "output", Text: extensionText(ext)}
}

func acpObservationActivity(update *acpprocessor.Update, obs *model.Observation, source string) service.ConsoleEvent {
	event := acpActivityEvent(update, source, obs.Cursor)
	switch update.Kind {
	case "plan_update", "plan_removed":
		bound, ok := boundPlanUpdate(update, obs)
		if ok {
			session := obs.GetSession()
			event.ACP.PlanIdentity = planIdentity(&bound, session.GetHarnessInstance(), session.GetSessionId())
		}
	case "subagent_update":
		event.ACP.Child = rootChildAnnouncement(obs)
	}
	return event
}

// Use the SDK's parsed entries for the preview, but offer an exact source
// only when it contains no invalid entries. Only an explicit empty array
// withdraws the previous suggestions.
func promptSuggestionCount(update *acpprocessor.Update) (count *int, allValid bool) {
	parsed := update.Value.PromptSuggestionsUpdate
	var body struct{ Suggestions []json.RawMessage }
	if update.Disposition != "decoded" || parsed == nil || json.Unmarshal(update.Raw, &body) != nil || body.Suggestions == nil {
		return nil, false
	}
	valid := 0
	for _, suggestion := range parsed.Suggestions {
		for _, block := range suggestion.Prompt {
			if block.Text == nil || strings.TrimSpace(block.Text.Text) != "" {
				valid++
				break
			}
		}
	}
	if valid == 0 && len(body.Suggestions) != 0 {
		return nil, false
	}
	return &valid, valid == len(body.Suggestions)
}

// A known suggestion with incompatible media must bypass the raw extension
// preview. Check its discriminator without trusting its payload as a source.
func isUnparsedPromptSuggestion(ext *model.Extension) bool {
	switch ext.GetType() {
	case promptSuggestionsKind:
		return true
	case runtime.ACPUpdateParamsSource, runtime.ACPReplaySource, "acp.session_update":
		var header struct {
			SessionUpdate string
			Update        struct{ SessionUpdate string }
		}
		return json.Unmarshal(ext.GetData(), &header) == nil &&
			(header.SessionUpdate == promptSuggestionsKind || header.Update.SessionUpdate == promptSuggestionsKind)
	default:
		return false
	}
}

func unparsedPromptSuggestion(source string) service.ConsoleEvent {
	return service.ConsoleEvent{Kind: "output", Text: "[ACP " + promptSuggestionsKind + "]",
		ACP: acpprocessor.Reference(source, "", promptSuggestionsKind, "")}
}

func isPromptSuggestionEvent(event service.ConsoleEvent) bool {
	return event.ACP != nil && event.ACP.Kind == promptSuggestionsKind
}

// Only captureObservation can supply a fillable suggestion reference. Never
// attach a generic record cursor to a count-only suggestion preview.
func attachACPActivityRef(event *service.ConsoleEvent, obs *model.Observation, ref *acpprocessor.Activity, turnID string) {
	if isPromptSuggestionEvent(*event) {
		count := event.ACP.ItemCount
		if ref != nil && ref.Kind == promptSuggestionsKind && ref.Source == "live" &&
			ref.Cursor != "" && ref.Cursor == obs.GetCursor() && ref.TurnID == obs.GetTurnId() &&
			count != nil && ref.ItemCount != nil && *count == *ref.ItemCount && ref.Valid() {
			event.ACP = ref
		}
		return
	}
	if event.ACP == nil {
		event.ACP = ref
	} else if ref != nil {
		event.ACP.Cursor = ref.Cursor
	}
	if event.ACP != nil {
		event.ACP.TurnID = turnID
	}
}

func boundPlanUpdate(update *acpprocessor.Update, obs *model.Observation) (acpprocessor.Update, bool) {
	if ext := paramsSource(obs); ext != nil {
		if ext.GetType() != runtime.ACPUpdateParamsSource {
			return acpprocessor.Update{}, false
		}
		inner, err := acpprocessor.ScopedUpdate(ext.Data, obs.GetSession().GetSessionId())
		if err != nil {
			return acpprocessor.Update{}, false
		}
		bound := acpprocessor.Decode(inner)
		return bound, bound.Kind == update.Kind
	}
	return *update, true
}

func planIdentity(update *acpprocessor.Update, harness, session string) string {
	if !validPlanKey(harness, 256) || !validPlanKey(session, 512) {
		return ""
	}
	var id string
	switch {
	case update.Value.PlanRemoved != nil:
		id = string(update.Value.PlanRemoved.PlanId)
	case update.Value.PlanUpdate != nil:
		plan := &update.Value.PlanUpdate.Plan
		switch {
		case plan.Items != nil:
			id = string(plan.Items.PlanId)
		case plan.Markdown != nil:
			id = string(plan.Markdown.PlanId)
		}
	}
	if !validPlanKey(id, 256) {
		return ""
	}
	sum := sha256.Sum256([]byte(harness + "\x00" + session + "\x00" + id))
	return hex.EncodeToString(sum[:])
}

func validPlanKey(key string, limit int) bool {
	return len(key) <= limit && strings.TrimSpace(key) != "" && strings.IndexFunc(key, unicode.IsControl) == -1
}

// Private summaries, child transcripts and declined tool requests stay behind
// the original cursor. Repeated compaction snapshots update one timeline row.
func acpScopedActivity(obs *model.Observation, source string) (service.ConsoleEvent, bool) {
	ext := obs.GetExtension()
	event := service.ConsoleEvent{Kind: "output"}
	switch ext.GetType() {
	case runtime.ACPChildUpdateSource:
		event.Text = "Provider child session activity"
		event.ACP = acpprocessor.Reference(source, obs.GetCursor(), "subagent_update", "")
		if ext.GetMediaType() == "application/json" && obs.GetSourceRecord() == nil {
			event.ACP.Child = scopedChildUpdate(obs.GetSession(), ext.GetData())
		}
	case runtime.ACPChildPermissionSource:
		event.Text = "Provider child permission declined by Commander policy"
		event.ACP = acpprocessor.Reference(source, obs.GetCursor(), "child_permission", "")
		if ext.GetMediaType() == "application/json" && obs.GetSourceRecord() == nil {
			params := childFields(ext.GetData(), "sessionId")
			event.ACP.Child = childActivity(obs.GetSession(), childString(params["sessionId"]), "blocked")
		}
	case runtime.ACPCompactionStateSource:
		var snapshot struct{ CompactionID, Status string }
		if json.Unmarshal(ext.GetData(), &snapshot) != nil || snapshot.CompactionID == "" {
			return service.ConsoleEvent{Kind: "output", Text: "Provider context compaction"}, true
		}
		event.Text = "Provider context compaction"
		switch snapshot.Status {
		case "in_progress":
			event.Text += " in progress"
		case "completed", "failed", "cancelled":
			event.Text += " " + snapshot.Status
		}
		id := sha256.Sum256([]byte(snapshot.CompactionID))
		event.ACP = acpprocessor.Reference(source, obs.GetCursor(), "compaction_update", hex.EncodeToString(id[:]))
		event.ACP.MessageOp = "replace"
	default:
		return service.ConsoleEvent{}, false
	}
	return event, true
}

// A raw replay extension has already been addressed to the root by the SDK.
// Prefer the original params when present and require their exact root binding.
func rootChildAnnouncement(obs *model.Observation) *acpprocessor.ChildActivity {
	ext := obs.GetSourceRecord()
	if ext == nil {
		ext = obs.GetExtension()
	}
	if ext.GetMediaType() != "application/json" {
		return nil
	}
	switch ext.GetType() {
	case runtime.ACPUpdateParamsSource:
		raw, err := acpprocessor.ScopedUpdate(ext.GetData(), obs.GetSession().GetSessionId())
		if err == nil {
			return announcedChild(obs.GetSession(), raw, "")
		}
	case "subagent_update", runtime.ACPReplaySource:
		if obs.GetSourceRecord() == nil {
			return announcedChild(obs.GetSession(), ext.GetData(), "")
		}
	}
	return nil
}

// The runtime emits these records only for addressed, verified children.
func scopedChildUpdate(root *model.SessionRef, data []byte) *acpprocessor.ChildActivity {
	params := childFields(data, "sessionId", "update")
	parent := childString(params["sessionId"])
	if parent == root.GetSessionId() || !validChildKey(parent, 4096) {
		return nil
	}
	update := params["update"]
	fields := childFields(update, "sessionUpdate", "sessionId", "state", "stopReason")
	switch childString(fields["sessionUpdate"]) {
	case "subagent_update":
		return announcedChild(root, update, parent)
	case "state_update":
		if state := childState(update); state != "" {
			return childActivity(root, parent, state)
		}
	}
	return nil
}

func announcedChild(root *model.SessionRef, raw []byte, parent string) *acpprocessor.ChildActivity {
	fields := childFields(raw, "sessionUpdate", "sessionId", "state")
	id := childString(fields["sessionId"])
	if childString(fields["sessionUpdate"]) != "subagent_update" || id == parent {
		return nil
	}
	state := ""
	if value := fields["state"]; value != nil {
		if bytes.Equal(value, []byte("null")) {
			state = "unset"
		} else if state = childState(value); state == "" {
			return nil
		}
	}
	return childActivity(root, id, state)
}

func childActivity(root *model.SessionRef, child, state string) *acpprocessor.ChildActivity {
	harness, session := root.GetHarnessInstance(), root.GetSessionId()
	if child == session || !validChildKey(harness, 256) ||
		!validChildKey(session, 4096) || !validChildKey(child, 4096) {
		return nil
	}
	sum := sha256.Sum256([]byte("child\x00" + harness + "\x00" + session + "\x00" + child))
	return &acpprocessor.ChildActivity{ID: hex.EncodeToString(sum[:]), State: state}
}

func validChildKey(key string, limit int) bool {
	return utf8.ValidString(key) && validPlanKey(key, limit)
}

// Read only the evidence fields, rejecting ambiguous duplicate keys and
// requiring their exact protocol spelling.
func childFields(raw []byte, names ...string) map[string]json.RawMessage {
	if !utf8.Valid(raw) || !json.Valid(raw) {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if token, err := dec.Token(); err != nil || token != json.Delim('{') {
		return nil
	}
	fields := make(map[string]json.RawMessage, len(names))
	for dec.More() {
		key, err := dec.Token()
		var value json.RawMessage
		if err != nil || dec.Decode(&value) != nil {
			return nil
		}
		for _, name := range names {
			if key == name {
				if fields[name] != nil {
					return nil
				}
				fields[name] = value
			}
		}
	}
	return fields
}

func childString(raw json.RawMessage) string {
	var value string
	if json.Unmarshal(raw, &value) != nil {
		return ""
	}
	return value
}

func childState(raw []byte) string {
	fields := childFields(raw, "state", "stopReason")
	if childString(fields["state"]) == "" {
		return ""
	}
	if reason := fields["stopReason"]; reason != nil && reason[0] != '"' && !bytes.Equal(reason, []byte("null")) {
		return ""
	}
	var state acp.StateUpdate
	if json.Unmarshal(raw, &state) != nil {
		return ""
	}
	switch {
	case state.Running != nil:
		return "running"
	case state.RequiresAction != nil:
		return "needs_action"
	case state.Idle != nil:
		idle := state.Idle
		switch {
		case idle.EndTurn != nil:
			return "completed"
		case idle.Cancelled != nil:
			return "stopped"
		case idle.MaxTokens != nil || idle.MaxTurnRequests != nil || idle.Refusal != nil || idle.Error != nil:
			return "failed"
		case idle.None != nil:
			return "idle"
		}
	}
	return "unknown"
}

func paramsSource(obs *model.Observation) *model.Extension {
	ext := obs.GetSourceRecord()
	if ext == nil {
		ext = obs.GetExtension()
	}
	switch ext.GetType() {
	case runtime.ACPUpdateParamsSource:
		return ext
	case "acp.source_omitted":
		var marker struct{ SourceType string }
		if json.Unmarshal(ext.Data, &marker) == nil && marker.SourceType == runtime.ACPUpdateParamsSource {
			return ext
		}
	}
	return nil
}

// observedToolDetail covers adapters without a wire peer.
func observedToolDetail(obs *model.Observation) *service.ToolDetail {
	ext := paramsSource(obs)
	if ext.GetType() != runtime.ACPUpdateParamsSource {
		return nil
	}
	inner, err := acpprocessor.ScopedUpdate(ext.Data, obs.GetSession().GetSessionId())
	if err != nil {
		return nil
	}
	d := wireToolDetail(inner)
	if d == nil || d.Key != obs.GetTool().GetCallId() {
		return nil
	}
	return d
}

// planDetail puts exact snapshots behind the owner-only event sequence claim.
func planDetail(obs *model.Observation, activity *acpprocessor.Activity) *service.ToolDetail {
	if activity != nil && activity.Kind == "plan_update" && activity.PlanIdentity != "" {
		update, ok := typedUpdate(obs)
		if !ok {
			update, ok = acpprocessor.ExtensionUpdate(obs.GetExtension())
		}
		if !ok {
			return nil
		}
		bound, ok := boundPlanUpdate(&update, obs)
		session := obs.GetSession()
		if !ok || planIdentity(&bound, session.GetHarnessInstance(), session.GetSessionId()) != activity.PlanIdentity {
			return nil
		}
		return itemPlanDetail(&bound)
	}
	update, ok := typedUpdate(obs)
	if !ok || update.Value.Plan == nil {
		return nil
	}
	entries, err := json.Marshal(update.Value.Plan.Entries)
	if err != nil {
		return nil
	}
	return &service.ToolDetail{Kind: "plan", Plan: entries}
}

func itemPlanDetail(update *acpprocessor.Update) *service.ToolDetail {
	if update.Value.PlanUpdate == nil || update.Value.PlanUpdate.Plan.Items == nil {
		return nil
	}
	// The generated ACP decoder normalizes absent or malformed arrays. Keep
	// an original supplied array so Pretty can distinguish a missing detail.
	var raw struct {
		Plan struct{ Entries json.RawMessage }
	}
	if json.Unmarshal(update.Raw, &raw) != nil || len(raw.Plan.Entries) == 0 ||
		len(raw.Plan.Entries) > service.MaxPlanDetailBytes || raw.Plan.Entries[0] != '[' {
		return nil
	}
	return &service.ToolDetail{Kind: "plan", Plan: raw.Plan.Entries}
}

// Claude can send a title in tool_call and the request ID later in an untitled
// tool_call_update. Only use arguments from the same active call.
func projectACPToolInput(event *service.ConsoleEvent, detail *service.ToolDetail, activeTools map[string]string) {
	if event.ToolID == "" {
		return
	}
	switch event.Kind {
	case "tool_result":
		delete(activeTools, event.ToolID)
	case "tool_call", "tool_update":
		if event.Name != "" {
			activeTools[event.ToolID] = event.Name
		}
		if detail != nil && detail.Key == event.ToolID && detail.Input != "" {
			name := activeTools[event.ToolID]
			if input := service.CommanderToolInput(name, json.RawMessage(detail.Input)); input != "" {
				// The output endpoint validates the scoped input against the tool name.
				event.Name, event.CommanderInput = name, input
			}
		}
	}
}

func idleSourcedEvent(obs *model.Observation, ref *acpprocessor.Activity) service.ConsoleEvent {
	var e service.ConsoleEvent
	switch {
	case obs.GetText() != nil:
		kind := "output"
		switch obs.GetText().Speaker {
		case model.Speaker_SPEAKER_USER:
			kind = "user"
		case model.Speaker_SPEAKER_ASSISTANT:
			kind = "text"
		}
		e = service.ConsoleEvent{Kind: kind, Text: previewText(obs.GetText().Text)}
	case obs.GetTool() != nil:
		e = consoleTool(obs.GetTool())
	case obs.GetInput() != nil:
		e = service.ConsoleEvent{Kind: "output", Text: "[Provider input request outside an active turn]"}
	case typedObservation(obs):
		e = acpExtensionEvent(obs, "live")
	case obs.GetExtension() != nil:
		ext := obs.GetExtension()
		if activity, ok := acpScopedActivity(obs, "live"); ok {
			e = activity
		} else if decoded, ok := acpprocessor.ExtensionUpdate(ext); ok {
			e = acpObservationActivity(&decoded, obs, "live")
		} else if ext.Type == "acp.source_omitted" || ext.Type == "acp.permission_request" || isUnparsedPromptSuggestion(ext) {
			e = acpExtensionEvent(obs, "live")
		} else {
			e = service.ConsoleEvent{Kind: "output", Text: "[Provider event: " + previewText(ext.Type) + "]"}
		}
	default:
		e = service.ConsoleEvent{Kind: "output", Text: "[Provider session activity]"}
	}
	turnID := obs.GetTurnId()
	if ref != nil {
		turnID = ref.TurnID
	}
	attachACPActivityRef(&e, obs, ref, turnID)
	return e
}
