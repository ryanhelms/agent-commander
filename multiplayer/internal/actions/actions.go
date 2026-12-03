// Package actions executes an authenticated child's named action against an owner-local grant.
package actions

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"syscall"
	"time"
	"unicode"

	"agentcommander.network/hostkit/argumentdigest"
	points "agentcommander.network/pilot/internal/registry"
	"agentcommander.network/pilot/internal/sharing"
)

type Resource struct {
	ID               string                `json:"id"`
	Name             string                `json:"name"`
	Kind             string                `json:"kind"`
	Target           string                `json:"target"`
	Branch           string                `json:"branch,omitempty"`
	Repository       string                `json:"repository,omitempty"`
	Base             string                `json:"base,omitempty"`
	Run              string                `json:"run,omitempty"`
	Workspace        string                `json:"workspace,omitempty"`
	WorkspaceAnchors string                `json:"workspaceAnchors,omitempty"`
	AutoStart        bool                  `json:"autoStart,omitempty"`
	Chat             bool                  `json:"chat,omitempty"`
	Coordinator      bool                  `json:"coordinator,omitempty"`
	Capabilities     *sharing.Capabilities `json:"capabilities,omitempty"`
}
type Grant struct {
	ID string `json:"id,omitempty"`
	// UsageID identifies this issuance across policy edits. Revocation retires it.
	UsageID   string    `json:"usageId,omitempty"`
	Peer      string    `json:"peer"`
	Group     string    `json:"group,omitempty"`
	Resource  string    `json:"resource"`
	Action    string    `json:"action"`
	ExpiresAt time.Time `json:"expiresAt"`
	MaxUses   int       `json:"maxUses,omitempty"`
	// Approval defaults to "ask". "auto" runs initiating actions within limits.
	Approval     string `json:"approval,omitempty"`
	BudgetTokens int    `json:"budgetTokens,omitempty"`
	Attribution  string `json:"attribution,omitempty"`
}
type Request struct {
	ID       string          `json:"id"`
	Peer     string          `json:"peer"`
	Group    string          `json:"group,omitempty"`
	Resource string          `json:"resource"`
	Action   string          `json:"action"`
	Payload  json.RawMessage `json:"payload"`
	Deadline time.Time       `json:"-"`
}
type Config struct {
	StateDir, CommanderSocket string
	Resources                 []Resource
	Grants                    []Grant
	// ReceivedRequest also recognizes initiating requests still awaiting a decision.
	ReceivedRequest func(peer, resource, request string) bool
	// GitHubToken selects a credential for this specific resource ID and capability.
	GitHubToken func(context.Context, string, string) (string, error)
	// ReadDesktopBuild adapts the local platform for application build evidence.
	ReadDesktopBuild func(context.Context, string) (DesktopBuild, error)
	// WorkspaceMilestone observes newly persisted recipient milestones.
	WorkspaceMilestone func(child, stage string, deliveredAt, at time.Time)
	// Controlled reports whether the owner has handed control of the
	// resource to the peer and the hand-over has not ended. A press on a
	// plugin page needs it.
	Controlled  func(peer, resource string) bool
	testGitHub  string
	testPushURL string
}

var (
	identifier                 = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:@-]{0,127}$`)
	ErrDenied                  = errors.New("action is outside the current local grant")
	ErrBudgetExhausted         = errors.New("grant token budget exhausted")
	ErrInvalid                 = errors.New("invalid action or target")
	ErrUncertain               = errors.New("outcome uncertain; reconcile the original operation")
	ErrConflict                = errors.New("operation identity or expected revision conflicts")
	ErrStaleRevision           = fmt.Errorf("shared revision changed: %w", ErrConflict)
	ErrBuildRequestExpired     = fmt.Errorf("app build proof request is outside its verification window: %w", ErrConflict)
	ErrDesktopBuildUnavailable = fmt.Errorf("no matching running app can provide build evidence: %w", ErrUnavailable)
	ErrCoordinatorInboxEnded   = errors.New("coordinator inbox has ended; discover an active coordinator before submitting a new operation")
	ErrUnavailable             = errors.New("owner-local resource or credential unavailable")
)

var actionFailures = [...]struct {
	err  error
	code string
}{
	{ErrStaleRevision, "stale_revision"},
	{ErrBuildRequestExpired, "build_request_expired"},
	{ErrConflict, "conflict"},
	{ErrDenied, "access_denied"},
	{ErrCoordinatorInboxEnded, "coordinator_inbox_ended"},
	{ErrBudgetExhausted, "budget_exhausted"},
	{ErrInvalid, "invalid_request"},
	{ErrDesktopBuildUnavailable, "app_build_unavailable"},
	{ErrUnavailable, "resource_unavailable"},
	{ErrUncertain, "outcome_uncertain"},
}

// FailureCode translates owner-local failures into the fixed vocabulary peers see.
func FailureCode(err error) string {
	for _, failure := range actionFailures {
		if errors.Is(err, failure.err) {
			return failure.code
		}
	}
	return "resource_unavailable"
}

// requestRefusal contains a validation message that is safe to send to the requester.
type requestRefusal string

func (r requestRefusal) Error() string { return string(r) }
func (r requestRefusal) Unwrap() error { return ErrInvalid }

// FailureReason returns a requester-facing explanation when the handler supplied one.
func FailureReason(err error) string {
	if errors.Is(err, ErrCoordinatorInboxEnded) {
		return ErrCoordinatorInboxEnded.Error()
	}
	var refusal requestRefusal
	if errors.As(err, &refusal) {
		return refusal.Error()
	}
	return ""
}

// ActionsVersion is the contract version of the device action point.
const ActionsVersion = 1

// A descriptor is a compiled device-side capability, independent of the broker.
// Registration is package-owned. Grant documents may select names but cannot install handlers.
// version is the contract the action was written against; zero means ActionsVersion.
// workspace marks the actions an offered workspace agent advertises.
type handler func(context.Context, Config, Resource, Request, string, bool) (json.RawMessage, error)
type descriptor struct {
	kind, name, description, payloadSchema string
	version                                int
	recoverable, workspace                 bool
	run                                    handler
}

// register checks the compiled actions as one named point: a repeated name or
// an action for another contract version is refused.
func register(entries ...descriptor) (map[string]descriptor, error) {
	named := make([]points.Entry[descriptor], 0, len(entries))
	for _, entry := range entries {
		if entry.kind == "" || entry.run == nil || entry.description == "" || !json.Valid([]byte(entry.payloadSchema)) {
			return nil, fmt.Errorf("%w: device action %q", points.ErrInvalid, entry.name)
		}
		named = append(named, points.Entry[descriptor]{Name: entry.name, Version: cmp.Or(entry.version, ActionsVersion), Impl: entry})
	}
	point, err := points.New("relay.actions", ActionsVersion, named...)
	if err != nil {
		return nil, err
	}
	bank := make(map[string]descriptor, len(entries))
	for _, entry := range point.Entries() {
		bank[entry.Name] = entry.Impl
	}
	return bank, nil
}

// CheckRegistry reports why the compiled device actions were refused, if they were.
// Device startup calls it before serving any request.
func CheckRegistry() error {
	if registryErr != nil {
		return fmt.Errorf("device action registry: %w", registryErr)
	}
	return nil
}
func repoHandler(ctx context.Context, cfg Config, r Resource, req Request, _ string, _ bool) (json.RawMessage, error) {
	return repoAction(ctx, cfg, r, req.Action, req.Payload)
}
func issueHandler(ctx context.Context, cfg Config, r Resource, req Request, _ string, _ bool) (json.RawMessage, error) {
	return issueAction(ctx, cfg, r, req.Action, req.Payload)
}
func agentHandler(ctx context.Context, cfg Config, r Resource, req Request, id string, recoverOnly bool) (json.RawMessage, error) {
	return ask(ctx, cfg, r, id, req.Payload, recoverOnly)
}

func registeredKind(r Resource) string {
	switch r.Kind {
	case "repo":
		return "repo"
	case "host":
		return "host"
	case "agent":
		if r.Chat {
			if r.Target == r.ID && !r.Coordinator && r.Workspace == "" {
				return "chat"
			}
			return ""
		}
		if !r.Coordinator {
			return "agent"
		}
		if identifier.MatchString(r.Run) {
			return "coordinator"
		}
	}
	return ""
}

// ResourceCapabilities advertises only actions for the enrolled local target.
func ResourceCapabilities(r Resource) []string {
	if r.Workspace != "" {
		if r.Kind != "agent" || r.Coordinator || !identifier.MatchString(r.Workspace) {
			return nil
		}
		return workspaceCapabilities()
	}
	return Capabilities(registeredKind(r))
}

// workspaceCapabilities lists the registered workspace actions in sorted order.
func workspaceCapabilities() []string {
	var names []string
	for _, entry := range registry {
		if entry.workspace {
			names = append(names, entry.name)
		}
	}
	sort.Strings(names)
	return names
}

func Capabilities(kind string) []string {
	var names []string
	for _, entry := range registry {
		if entry.kind == kind {
			names = append(names, entry.name)
		}
	}
	sort.Strings(names)
	return names
}
func hash(data []byte) string { h := sha256.Sum256(data); return hex.EncodeToString(h[:]) }
func strict(raw []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return ErrInvalid
	}
	var extra any
	if !errors.Is(d.Decode(&extra), io.EOF) {
		return ErrInvalid
	}
	return nil
}
func answer(v any) (json.RawMessage, error) { b, e := json.Marshal(v); return b, e }

type receipt struct {
	Digest   string          `json:"digest"`
	Grant    string          `json:"grant"`
	Resource string          `json:"resource,omitempty"`
	Action   string          `json:"action,omitempty"`
	Status   string          `json:"status"`
	Result   json.RawMessage `json:"result,omitempty"`
	Failure  string          `json:"failure,omitempty"`
	Reason   string          `json:"reason,omitempty"`
}

func privateDir(path string) error {
	if !filepath.IsAbs(path) {
		return ErrInvalid
	}
	if err := os.MkdirAll(path, 0700); err != nil {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return ErrUnavailable
	}
	return nil
}
func save(path string, v any) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".next-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = json.NewEncoder(f).Encode(v); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err = os.Rename(f.Name(), path); err != nil {
		return err
	}
	parent, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer parent.Close()
	return parent.Sync()
}
func load(path string) (receipt, error) {
	f, err := os.Open(path)
	if err != nil {
		return receipt{}, err
	}
	defer f.Close()
	return decodeReceipt(f)
}

// loadBudgetReceipt opens without blocking on a FIFO and checks the opened
// object, so replacing a path after a separate stat cannot make preflight
// wait on a special file. Same-user concurrent mutation is not fenced.
func loadBudgetReceipt(path string) (receipt, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return receipt{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return receipt{}, ErrUnavailable
	}
	return decodeBudgetReceipt(f)
}

// The approval preflight conservatively rejects ambiguous or oversized legacy
// values. Execute retains its existing decoder and remains the final check.
func decodeBudgetReceipt(r io.Reader) (receipt, error) {
	const maxReceipt = 256 << 10
	raw, err := io.ReadAll(io.LimitReader(r, maxReceipt+1))
	if err != nil || len(raw) > maxReceipt || argumentdigest.ValidateNetworkObject(raw) != nil {
		return receipt{}, ErrUnavailable
	}
	// Go matches struct fields without case. Opaque result objects can contain
	// case-distinct keys, but receipt field aliases must be unambiguous.
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		return receipt{}, ErrUnavailable
	}
	known := []string{"digest", "grant", "resource", "action", "status", "result", "failure", "reason"}
	seen := make(map[string]bool, len(known))
	for name := range top {
		for _, field := range known {
			if strings.EqualFold(name, field) {
				if seen[field] {
					return receipt{}, ErrUnavailable
				}
				seen[field] = true
				break
			}
		}
	}
	var value receipt
	if err := json.Unmarshal(raw, &value); err != nil || len(value.Digest) != 64 ||
		strings.TrimSpace(value.Grant) == "" || strings.ContainsFunc(value.Grant, unicode.IsControl) ||
		(value.Status != "started" && value.Status != "completed" && value.Status != "failed") ||
		(value.Resource != "" && !identifier.MatchString(value.Resource)) ||
		(value.Action != "" && !identifier.MatchString(value.Action)) {
		return receipt{}, ErrUnavailable
	}
	for _, b := range value.Digest {
		if !(b >= '0' && b <= '9' || b >= 'a' && b <= 'f') {
			return receipt{}, ErrUnavailable
		}
	}
	return value, nil
}

// validateBudgetTokens checks only results that the existing usage calculation
// charges to this grant. Other actions may use "tokens" for unrelated data.
func validateBudgetTokens(result json.RawMessage) error {
	if len(result) > 0 && bytes.HasPrefix(bytes.TrimSpace(result), []byte("{")) {
		var fields map[string]json.RawMessage
		if json.Unmarshal(result, &fields) != nil {
			return ErrUnavailable
		}
		tokensSeen := false
		for name, rawCount := range fields {
			if !strings.EqualFold(name, "tokens") {
				continue
			}
			if tokensSeen {
				return ErrUnavailable
			}
			tokensSeen = true
			var count int
			if bytes.Equal(bytes.TrimSpace(rawCount), []byte("null")) || json.Unmarshal(rawCount, &count) != nil || count < 0 {
				return ErrUnavailable
			}
		}
	}
	return nil
}

func decodeReceipt(r io.Reader) (receipt, error) {
	var value receipt
	err := json.NewDecoder(io.LimitReader(r, 256<<10)).Decode(&value)
	return value, err
}

// reserve serializes admissions only. A process death after reservation never causes
// another mutating call. Completed results remain retrievable while access is authorized.
func reserve(dir, path, digest string, grant Grant, priorDigests ...string) (receipt, bool, error) {
	lock, e := os.OpenFile(filepath.Join(dir, ".lock"), os.O_RDWR|os.O_CREATE, 0600)
	if e != nil {
		return receipt{}, false, e
	}
	defer lock.Close()
	if e = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); e != nil {
		return receipt{}, false, e
	}
	r, e := load(path)
	if e == nil {
		if r.Digest != digest && !slices.Contains(priorDigests, r.Digest) {
			return r, false, ErrConflict
		}
		return r, false, nil
	}
	if !errors.Is(e, os.ErrNotExist) {
		return receipt{}, false, e
	}
	if err := checkLimits(dir, grant); err != nil {
		return receipt{}, false, err
	}
	r = receipt{Digest: digest, Grant: grant.ReceiptKey(), Resource: grant.Resource, Action: grant.Action, Status: "started"}
	return r, true, save(path, r)
}

// IsFollowUp identifies actions whose handler must verify the initiating request.
func IsFollowUp(action string) bool {
	switch action {
	case "agent.status", "agent.result", "thread.read", "thread.comment":
		return true
	}
	return false
}

// ReceiptKey preserves existing receipts for grants issued by older devices.
func (g Grant) ReceiptKey() string {
	if g.UsageID != "" {
		return g.UsageID
	}
	key, _ := json.Marshal([]any{g.ID, g.Peer, g.Resource, g.Action, g.ExpiresAt.UTC()})
	return hash(key)
}

func activeGrant(cfg Config, req Request) (Grant, bool) {
	for _, g := range cfg.Grants {
		if g.Peer == req.Peer && g.Group == req.Group && g.Resource == req.Resource && g.Action == req.Action && g.ExpiresAt.After(time.Now()) && g.MaxUses >= 0 && g.BudgetTokens >= 0 {
			return g, true
		}
	}
	return Grant{}, false
}

func receiptDir(cfg Config) string { return filepath.Join(cfg.StateDir, "device-action-receipts") }

func receiptID(peer, request string) string { return hash([]byte(peer + "\x00" + request)) }

// HasRequestReceipt checks the original peer, resource and initiating action.
func HasRequestReceipt(cfg Config, peer, resource, request string) bool {
	r, err := load(filepath.Join(receiptDir(cfg), receiptID(peer, request)+".json"))
	if err != nil {
		return false
	}
	if r.Action != "" {
		return !IsFollowUp(r.Action) && r.Resource == resource
	}
	// Older receipts store the grant fingerprint without separate policy fields.
	for _, g := range cfg.Grants {
		if g.Peer == peer && g.Resource == resource && !IsFollowUp(g.Action) && g.ReceiptKey() == r.Grant {
			return true
		}
	}
	return false
}

// ResultTokens returns provider usage included in an action answer.
func ResultTokens(result json.RawMessage) int {
	var value struct{ Tokens int }
	if json.Unmarshal(result, &value) == nil && value.Tokens > 0 {
		return value.Tokens
	}
	return 0
}

func checkLimits(dir string, grant Grant) error {
	return checkLimitsWithPreflight(dir, grant, false)
}

func checkLimitsWithPreflight(dir string, grant Grant, preflight bool) error {
	if IsFollowUp(grant.Action) || grant.MaxUses == 0 && grant.BudgetTokens == 0 {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	key := grant.ReceiptKey()
	uses, remaining := 0, grant.BudgetTokens
	for _, entry := range entries {
		if filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		read := load
		if preflight {
			read = loadBudgetReceipt
		}
		r, err := read(path)
		if err != nil {
			return err
		}
		if r.Grant == key && !IsFollowUp(r.Action) {
			uses++
			if grant.BudgetTokens > 0 {
				if preflight {
					if err := validateBudgetTokens(r.Result); err != nil {
						return err
					}
				}
				remaining -= ResultTokens(r.Result)
				if remaining <= 0 {
					return ErrBudgetExhausted
				}
			}
		}
	}
	if grant.MaxUses > 0 && uses >= grant.MaxUses {
		return ErrDenied
	}
	return nil
}

// CheckBudget lets the device refuse a spent budget before asking for approval.
// Execute rechecks the limits under the admission lock before reserving a use.
func CheckBudget(cfg Config, req Request) error {
	g, ok := activeGrant(cfg, req)
	if !ok || g.BudgetTokens == 0 || IsFollowUp(req.Action) {
		return nil
	}
	dir := receiptDir(cfg)
	path := filepath.Join(dir, receiptID(req.Peer, req.ID)+".json")
	if _, err := os.Stat(path); err == nil {
		// Keep the replay exemption, but do not ask for approval when its
		// persisted receipt cannot be read. Execute still checks its digest.
		stored, err := loadBudgetReceipt(path)
		if err != nil {
			return ErrUnavailable
		}
		if stored.Grant == g.ReceiptKey() && !IsFollowUp(stored.Action) {
			if err := validateBudgetTokens(stored.Result); err != nil {
				return ErrUnavailable
			}
		}
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return ErrUnavailable
	}
	// A dangling ledger or ancestor symlink also reports not-exist through
	// Stat and ReadDir. Only a genuinely absent ledger is an empty inventory.
	if _, err := os.Stat(dir); err != nil {
		if !errors.Is(err, os.ErrNotExist) || !missingLedgerAncestorsAreDirectories(dir) {
			return ErrUnavailable
		}
		return nil
	}
	g.MaxUses = 0
	if err := checkLimitsWithPreflight(dir, g, true); err != nil {
		if errors.Is(err, ErrBudgetExhausted) {
			return ErrBudgetExhausted
		}
		return ErrUnavailable
	}
	return nil
}

// missingLedgerAncestorsAreDirectories distinguishes absent path components
// from a dangling link or inaccessible existing ancestor. It does not fence
// concurrent changes by another process.
func missingLedgerAncestorsAreDirectories(path string) bool {
	for {
		info, err := os.Lstat(path)
		if err == nil {
			if info.Mode()&os.ModeSymlink != 0 {
				info, err = os.Stat(path)
			}
			return err == nil && info.IsDir()
		}
		if !errors.Is(err, os.ErrNotExist) {
			return false
		}
		next := filepath.Dir(path)
		if next == path {
			return false
		}
		path = next
	}
}

// A display ID can be reused. Bind a receipt to the original target and only
// recognize an earlier binding when the owner retained it during a workspace rebind.
func actionReceiptDigest(req Request, resource Resource, anchor string) string {
	binding := []any{req, resource.Kind, anchor, resource.Repository, resource.Branch, resource.Base, resource.Run, resource.Coordinator}
	if resource.Workspace != "" {
		binding = append(binding, resource.Workspace)
	}
	raw, _ := json.Marshal(binding)
	return hash(raw)
}

func Execute(ctx context.Context, cfg Config, req Request) (json.RawMessage, error) {
	if !identifier.MatchString(req.ID) || !identifier.MatchString(req.Peer) || !identifier.MatchString(req.Resource) || len(req.Payload) > 128<<10 || len(req.Payload) == 0 || !json.Valid(req.Payload) {
		return nil, ErrInvalid
	}
	var resource Resource
	for _, r := range cfg.Resources {
		if r.ID == req.Resource {
			if resource.ID != "" {
				return nil, ErrInvalid
			}
			resource = r
		}
	}
	implementation, known := registry[req.Action]
	if !known || resource.ID == "" || implementation.kind != registeredKind(resource) || !slices.Contains(ResourceCapabilities(resource), req.Action) {
		return nil, ErrDenied
	}
	grant, ok := activeGrant(cfg, req)
	if !ok {
		return nil, ErrDenied
	}
	dir := receiptDir(cfg)
	if e := privateDir(dir); e != nil {
		return nil, ErrUnavailable
	}
	identity := receiptID(req.Peer, req.ID)
	path := filepath.Join(dir, identity+".json")
	var canonical map[string]any
	decoder := json.NewDecoder(bytes.NewReader(req.Payload))
	decoder.UseNumber()
	if err := decoder.Decode(&canonical); err != nil || canonical == nil {
		return nil, ErrInvalid
	}
	req.Payload, _ = json.Marshal(canonical)
	digest := actionReceiptDigest(req, resource, resource.Target)
	var priorDigests []string
	var priorTargets map[string]string
	if resource.Workspace != "" && resource.WorkspaceAnchors != "" {
		priorTargets = make(map[string]string)
		for _, anchor := range strings.Split(resource.WorkspaceAnchors, ",") {
			prior := actionReceiptDigest(req, resource, anchor)
			priorDigests = append(priorDigests, prior)
			priorTargets[prior] = anchor
		}
	}
	r, fresh, e := reserve(dir, path, digest, grant, priorDigests...)
	if e != nil {
		if errors.Is(e, ErrConflict) || errors.Is(e, ErrDenied) || errors.Is(e, ErrBudgetExhausted) {
			return nil, e
		}
		return nil, ErrUnavailable
	}
	if !fresh {
		switch r.Status {
		case "completed":
			return r.Result, nil
		case "failed":
			if r.Failure == ErrInvalid.Error() && r.Reason != "" {
				return nil, requestRefusal(r.Reason)
			}
			for _, failure := range actionFailures {
				if r.Failure == failure.err.Error() {
					return nil, failure.err
				}
			}
			return nil, ErrUnavailable
		}
		if !implementation.recoverable {
			return nil, ErrUncertain
		}
		// Recovery keeps using the anchor pinned when this operation was reserved.
		if original, ok := priorTargets[r.Digest]; ok {
			resource.Target = original
		}
		// Read-only handlers and worker receipt lookup can reconcile a started record.
	}
	timed, cancel := context.WithDeadline(ctx, grant.ExpiresAt)
	defer cancel()
	r.Result, e = implementation.run(timed, cfg, resource, req, identity, !fresh)
	if e != nil {
		if !fresh || errors.Is(e, ErrUncertain) || errors.Is(e, context.Canceled) || errors.Is(e, context.DeadlineExceeded) {
			return nil, ErrUncertain
		}
		r.Status = "failed"
		r.Reason = FailureReason(e)
		for _, failure := range actionFailures {
			if errors.Is(e, failure.err) {
				r.Failure = failure.err.Error()
				break
			}
		}
		r.Result = nil
	} else {
		r.Status = "completed"
	}
	if err := save(path, r); err != nil {
		return nil, ErrUncertain
	}
	return r.Result, e
}
