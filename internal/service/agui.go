package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"agentcommander/internal/acpprocessor"
	"agentcommander/internal/events"
)

// Commander multiplexes a workspace through AG-UI state events. Each worker
// carries its own list of protocol messages and its original console fallback.
type aguiMessageMetadata struct {
	ACP        *acpprocessor.Activity   `json:"acp"`
	ACPSources []*acpprocessor.Activity `json:"acpSources,omitempty"`
}

// Folded tool progress and results can each point at different source records.
// Keep their order while preserving the latest-reference field for older clients.
func (m *aguiMessage) recordSource(source *acpprocessor.Activity) {
	if source == nil {
		return
	}
	if m.Metadata == nil {
		m.Metadata = &aguiMessageMetadata{ACP: source}
		return
	}
	meta := m.Metadata
	previous := meta.ACP
	meta.ACP = source
	sameRecord := func(other *acpprocessor.Activity) bool {
		return other == source || (source.Cursor != "" && other.Source == source.Source && other.Cursor == source.Cursor)
	}
	if len(meta.ACPSources) == 0 {
		if !sameRecord(previous) {
			meta.ACPSources = []*acpprocessor.Activity{previous, source}
		}
		return
	}
	for i, ref := range meta.ACPSources {
		if sameRecord(ref) {
			meta.ACPSources[i] = source
			return
		}
	}
	meta.ACPSources = append(meta.ACPSources, source)
}

type aguiMessage struct {
	sequence   int
	Metadata   *aguiMessageMetadata `json:"metadata,omitempty"`
	ID         string               `json:"id"`
	Role       string               `json:"role"`
	Content    *string              `json:"content,omitempty"`
	ToolCalls  []aguiToolCall       `json:"toolCalls,omitempty"`
	ToolCallID string               `json:"toolCallId,omitempty"`
	Error      string               `json:"error,omitempty"`
}

type aguiToolCall struct {
	ID       string       `json:"id"`
	Type     string       `json:"type"`
	Function aguiFunction `json:"function"`
}

type aguiFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type aguiWorker struct {
	Worker
	Messages []aguiMessage `json:"messages,omitempty"`
}

func (worker *aguiWorker) projectMessages() {
	worker.Messages = aguiMessages(worker.ID, worker.Console)
	worker.Console = nil
}

type aguiRun struct {
	Run
	Workers []aguiWorker `json:"workers"`
}

type aguiWorkspace struct {
	Runs []json.RawMessage `json:"runs"`
}

type aguiPatch struct {
	Op    string `json:"op"`
	Path  string `json:"path"`
	Value any    `json:"value,omitempty"`
}

type aguiStateEvent struct {
	Type     string         `json:"type"`
	Snapshot *aguiWorkspace `json:"snapshot,omitempty"`
	Delta    []aguiPatch    `json:"delta,omitempty"`
}

func aguiMessages(workerID string, events []ConsoleEvent) []aguiMessage {
	var messages []aguiMessage
	type toolProjection struct {
		call, result      int
		detail, text      strings.Builder
		arguments, output string
	}
	tools := make(map[string]*toolProjection)
	type messageIdentity struct{ role, kind, id string }
	addressed := make(map[messageIdentity]int)
	for _, item := range events {
		message := aguiMessage{sequence: item.Sequence, ID: fmt.Sprintf("%s:%d", workerID, item.Sequence), Role: "assistant"}
		if namespace, id, op := item.textAddress(); op != "" {
			switch item.Kind {
			case "user":
				message.Role = "user"
			case "output", "thinking":
				message.Role = "system"
			}
			identity := messageIdentity{message.Role, namespace, id}
			if index, exists := addressed[identity]; exists {
				previous := &messages[index]
				content := item.Text
				if op == "append" && previous.Content != nil {
					content = *previous.Content + content
				}
				previous.Content = &content
				previous.recordSource(item.ACP)
			} else {
				message.Content = &item.Text
				message.recordSource(item.ACP)
				addressed[identity] = len(messages)
				messages = append(messages, message)
			}
			continue
		}
		var tool *toolProjection
		var callID string
		if item.ToolID != "" && (item.Kind == "tool_call" || item.Kind == "tool_update" || item.Kind == "tool_result") {
			callID = workerID + ":" + item.ToolID
			tool = tools[callID]
			if tool == nil {
				tool = &toolProjection{call: -1, result: -1}
				tools[callID] = tool
			}
		}
		switch item.Kind {
		case "text":
			if item.Text == "" {
				continue
			}
			message.Content = &item.Text
		case "user":
			message.Role, message.Content = "user", &item.Text
		case "output", "thinking":
			message.Role, message.Content = "system", &item.Text
		case "tool_call", "tool_update":
			if tool == nil || (tool.call < 0 && item.Name == "") {
				text := item.TerminalText()
				message.Role, message.Content = "system", &text
				break
			}
			// Keep each progress message as detail. The result controls the
			// row's status, and the chronological console keeps the phases.
			if item.CommanderInput != "" {
				tool.arguments = item.CommanderInput
			} else if tool.arguments == "" && item.Name != "" {
				tool.arguments = item.Text
			}
			appendToolText(&tool.detail, item.Text)
			if tool.call >= 0 {
				messages[tool.call].recordSource(item.ACP)
				if item.Name != "" {
					messages[tool.call].ToolCalls[0].Function.Name = item.Name
				}
				continue
			}
			tool.call = len(messages)
			message.ToolCalls = []aguiToolCall{{ID: callID, Type: "function", Function: aguiFunction{Name: item.Name}}}
		case "tool_result":
			// A retained result can outlive its call. Carry the reference so
			// clients can still display the result and correlate it if possible.
			if tool == nil {
				message.Role, message.Content = "system", &item.Text
				break
			}
			appendToolText(&tool.text, item.TerminalText())
			if item.Text != "" {
				tool.output = item.Text
			}
			if tool.result >= 0 {
				messages[tool.result].recordSource(item.ACP)
				if failure := item.ToolFailure(); failure != "" {
					messages[tool.result].Error = failure
				}
				continue
			}
			tool.result = len(messages)
			message.Role, message.ToolCallID = "tool", callID
			message.Error = item.ToolFailure()
		default:
			continue
		}
		message.recordSource(item.ACP)
		messages = append(messages, message)
	}
	for _, tool := range tools {
		if tool.call >= 0 {
			function := &messages[tool.call].ToolCalls[0].Function
			detail := tool.detail.String()
			failed := tool.result >= 0 && messages[tool.result].Error != ""
			args, _ := json.Marshal(struct {
				Detail    string             `json:"detail,omitempty"`
				Commander *commanderActivity `json:"commander,omitempty"`
			}{detail, correlateCommanderTool(function.Name, tool.arguments, tool.output, failed)})
			function.Arguments = string(args)
		}
		if tool.result >= 0 {
			text := tool.text.String()
			messages[tool.result].Content = &text
		}
	}
	return messages
}

func appendToolText(out *strings.Builder, text string) {
	if text == "" {
		return
	}
	if out.Len() > 0 {
		out.WriteByte('\n')
	}
	out.WriteString(text)
}

// Attributes are generated from the service's ordinary wire structs. The feed
// owns the output and message fields, and encodes each child independently.
func (p *workspaceProjection) workerAttributes(w *Worker) json.RawMessage {
	return p.encode(struct {
		*Worker
		Output  string         `json:"output,omitempty"`
		Console []ConsoleEvent `json:"console,omitempty"`
	}{Worker: w})
}

func (p *workspaceProjection) runAttributes(r *Run) json.RawMessage {
	return p.encode(struct {
		*Run
		Workers  []*Worker   `json:"workers,omitempty"`
		Requests []*Question `json:"requests"`
	}{Run: r, Requests: append([]*Question{}, r.Requests...)})
}

type consoleProjectionState struct {
	events []ConsoleEvent
	plain  bool
}

func (p *workspaceProjection) reconcileWorker(v *workspaceWorker, w *Worker, initial bool) ([]aguiPatch, bool) {
	attrs := p.workerAttributes(w)
	var delta []aguiPatch
	changed := initial
	if !bytes.Equal(attrs, v.attributes) {
		if !initial && p.incrementalReaders > 0 {
			delta = append(delta, attributePatches(v.path, v.attributes, attrs)...)
		}
		v.attributes = attrs
		changed = true
	}
	v.telemetry, v.claudeProgress = w.Telemetry, w.ClaudeProgress
	if initial || w.Output != v.output {
		next := splitOutput(w.Output)
		if !initial && p.incrementalReaders > 0 {
			delta = append(delta, reconcileChunks(v.path+"/outputChunks", v.chunks, next)...)
		}
		v.chunks, v.output = next, w.Output
		changed = true
	}
	console := v.projectionState.(*consoleProjectionState)
	if initial || !slices.Equal(w.Console, console.events) {
		next := aguiMessages(w.ID, w.Console)
		if !initial && p.incrementalReaders > 0 {
			delta = append(delta, messagePatches(v.path+"/messages", v.messages, next)...)
		}
		v.messages = next
		console.events, console.plain = w.Console, plainConsole(w.Console)
		changed = true
	}
	if changed {
		v.encoded = [2]json.RawMessage{}
	}
	return delta, changed
}

// Run and worker positions are append-only in the Commander store.
func (p *workspaceProjection) rebuild(runs []*Run) {
	initializing := p.workers == nil
	if initializing {
		p.workers = make(map[string]*workspaceWorker)
	}
	p.err = nil
	changed := initializing
	var patches []aguiPatch
	for i, r := range runs {
		path := "/runs/" + strconv.Itoa(i)
		newRun := i == len(p.runs)
		if newRun {
			p.runs = append(p.runs, &workspaceRun{id: r.ID})
			p.structureRevision = p.revision + 1
		}
		item := p.runs[i]
		attributes := p.runAttributes(r)
		runChanged := newRun || !bytes.Equal(item.attributes, attributes)
		if !newRun && runChanged && p.incrementalReaders > 0 {
			patches = append(patches, attributePatches(path, item.attributes, attributes)...)
		}
		item.attributes = attributes
		for j, w := range r.Workers {
			newWorker := j == len(item.workers)
			if newWorker {
				item.workers = append(item.workers, &workspaceWorker{
					run:             item,
					path:            path + "/workers/" + strconv.Itoa(j),
					projectionState: &consoleProjectionState{},
				})
			}
			v := item.workers[j]
			workerDelta, dirty := p.reconcileWorker(v, w, newWorker)
			if dirty {
				runChanged = true
				if !newRun && p.incrementalReaders > 0 {
					if newWorker {
						patches = append(patches, aguiPatch{"add", path + "/workers/-", p.encodeWorker(v, true)})
					} else {
						patches = append(patches, workerDelta...)
					}
				}
			}
			p.workers[w.ID] = v
		}
		if runChanged {
			changed = true
			item.changed = p.revision + 1
			item.encoded = [2]json.RawMessage{}
			if newRun && !initializing && p.incrementalReaders > 0 {
				patches = append(patches, aguiPatch{"add", "/runs/-", p.encodeRun(item, true)})
			}
		}
	}
	if changed {
		p.commit(patches)
	}
}

func plainConsole(events []ConsoleEvent) bool {
	for _, e := range events {
		// An addressed event can change a message an earlier event created.
		if e.ACP != nil && e.ACP.MessageOp != "" || e.TextOp != "" {
			return false
		}
		switch e.Kind {
		case "text", "user", "output":
		default:
			return false
		}
	}
	return true
}

func (p *workspaceProjection) updateWorker(w *Worker, appended string, events []ConsoleEvent) {
	v := p.workers[w.ID]
	if v == nil {
		return
	} // a structural commit publishes membership before output is accepted
	var patches []aguiPatch
	if v.output != w.Output || appended != "" {
		v.chunks, patches = outputPatches(v.path+"/outputChunks", v.chunks, len(v.output), appended, w.Output)
		v.output = w.Output
	}
	if v.telemetry != w.Telemetry || v.claudeProgress != w.ClaudeProgress {
		attrs := p.workerAttributes(w)
		if p.incrementalReaders > 0 {
			patches = append(patches, attributePatches(v.path, v.attributes, attrs)...)
		}
		v.telemetry, v.claudeProgress, v.attributes = w.Telemetry, w.ClaudeProgress, attrs
	}
	console := v.projectionState.(*consoleProjectionState)
	if len(events) > 0 {
		var next []aguiMessage
		extendsLast := len(console.events) > 0 && events[0].Sequence <= console.events[len(console.events)-1].Sequence
		if console.plain && !extendsLast && plainConsole(events) && len(w.Console) > 0 {
			first := w.Console[0].Sequence
			keep := 0
			for keep < len(v.messages) && v.messages[keep].sequence < first {
				keep++
			}
			start := len(w.Console)
			for start > 0 && w.Console[start-1].Sequence >= events[0].Sequence {
				start--
			}
			next = append(v.messages[keep:], aguiMessages(w.ID, w.Console[start:])...)
		} else {
			next = aguiMessages(w.ID, w.Console)
			console.plain = plainConsole(w.Console)
		}
		if p.incrementalReaders > 0 {
			patches = append(patches, messagePatches(v.path+"/messages", v.messages, next)...)
		}
		v.messages = next
	}
	console.events = w.Console
	v.encoded = [2]json.RawMessage{}
	v.run.encoded = [2]json.RawMessage{}
	v.run.changed = p.revision + 1
	p.commit(patches)
}

func (s *service) notifyConsole() {
	if s.workspace != nil {
		s.workspace.rebuild(s.agentsState().Runs)
	}
	s.notifyOperations("")
	s.publish(topicWorkspaceChanged)
}

func (s *service) notifyConsoleOutput(worker *Worker, appendedText string, appendedEvents []ConsoleEvent) {
	if s.workspace != nil {
		s.workspace.updateWorker(worker, appendedText, appendedEvents)
	}
	s.notifyOperations(worker.ID)
	s.publish(topicWorkspaceOutput)
}

func (s *service) streamConsole(w http.ResponseWriter, r *http.Request) {
	incremental := r.URL.Query().Get("projection") == "incremental"
	s.mu.Lock()
	// One slot: wakes coalesce, and each wake drains the feed to its latest frame.
	notify, unsubscribe, err := s.eventBus().Subscribe(events.Subscription{Pattern: "workspace.*"})
	if err != nil {
		s.mu.Unlock()
		respondError(w, err)
		return
	}
	if s.workspace == nil {
		s.workspace = &workspaceProjection{plugins: s.pluginProjectionsCopy()}
		s.workspace.rebuild(s.agentsState().Runs)
	}
	feed := s.workspace
	feed.readers++
	if incremental {
		feed.incrementalReaders++
	}
	cursor := feed.revision
	initial, err := feed.snapshot(incremental, false)
	s.mu.Unlock()
	defer func() {
		unsubscribe()
		s.mu.Lock()
		feed.readers--
		if incremental {
			feed.incrementalReaders--
			if feed.incrementalReaders == 0 {
				feed.frames = nil
				feed.frameBytes = 0
			}
		}
		if feed.readers == 0 {
			s.workspace = nil
		}
		s.mu.Unlock()
	}()
	if err != nil {
		respondError(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	controller := http.NewResponseController(w)
	write := func(raw []byte) error {
		_ = controller.SetWriteDeadline(time.Now().Add(8 * time.Second))
		if _, err := w.Write(raw); err != nil {
			return err
		}
		return controller.Flush()
	}
	if write(initial) != nil {
		return
	}
	go s.restoreNativeHistories(context.WithoutCancel(r.Context()))
	heartbeat := time.NewTicker(5 * time.Second)
	defer heartbeat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-heartbeat.C:
			if write([]byte(": heartbeat\n\n")) != nil {
				return
			}
		case <-notify:
			for {
				s.mu.Lock()
				frame, next, err := feed.next(cursor, incremental)
				s.mu.Unlock()
				if err != nil {
					return
				}
				if next == cursor {
					break
				}
				cursor = next
				if len(frame) > 0 && write(frame) != nil {
					return
				}
			}
		}
	}
}
