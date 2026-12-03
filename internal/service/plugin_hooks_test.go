package service

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"agentcommander/internal/plugins"
	"agentcommander/internal/toolregistry"
)

// hookFixture installs each manifest with this test binary serving as
// pluginfixture, and binds the compiled tools beside them.
func hookFixture(t *testing.T, compiled []toolregistry.Tool, manifests ...map[string]any) *fixture {
	t.Helper()
	dir := t.TempDir()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	program, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(pageFixtureMode, "pages")
	for _, manifest := range manifests {
		pkg := t.TempDir()
		if err := os.MkdirAll(filepath.Join(pkg, "bin"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(pkg, "bin", "server"), program, 0o755); err != nil {
			t.Fatal(err)
		}
		manifest["schema"], manifest["version"], manifest["api"] = 2, "1.0.0", "1"
		manifest["runtime"] = map[string]any{"command": []string{"bin/server"}, "env_allow": []string{pageFixtureMode}}
		raw, _ := json.Marshal(manifest)
		if err := os.WriteFile(filepath.Join(pkg, plugins.ManifestName), raw, 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := plugins.Install(context.Background(), dir, pkg, plugins.InstallOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	host := plugins.NewHost(dir)
	t.Cleanup(host.Close)
	f := &fixture{t: t, dir: dir, p: recorder{make(chan LaunchSpec, 10), make(chan string, 10)}}
	if f.api, err = NewWithTools(dir, f.p, ToolSource{Compiled: compiled, Plugins: host}); err != nil {
		t.Fatal(err)
	}
	return f
}

// guardManifest is a plugin whose hooks answer by their last ID segment (see
// pluginfixture), with a route that reports what it observed.
func guardManifest(id string, hooks ...map[string]any) map[string]any {
	capabilities := map[string][]string{}
	for _, hook := range hooks {
		mode, op := hook["mode"].(string), hook["operation"].(string)
		if !slices.Contains(capabilities[mode], op) {
			capabilities[mode] = append(capabilities[mode], op)
		}
	}
	return map[string]any{
		"id": id, "name": "Guard", "capabilities": capabilities,
		"contributes": map[string]any{
			"hooks.operations": hooks,
			"routes":           []any{map[string]any{"path": "/events", "method": "GET", "auth": "plugin"}},
		},
	}
}

func veto(id, operation string) map[string]any {
	return map[string]any{"id": id, "operation": operation, "mode": "veto"}
}

func writeTool(calls *atomic.Int32) toolregistry.Tool {
	return toolregistry.Tool{
		Descriptor: toolregistry.Descriptor{
			ID: "acme.test.note_create", Version: 1, Action: toolregistry.Write,
			Description: "Create a note.", InputSchema: json.RawMessage(`{"type":"object","properties":{"text":{"type":"string"}}}`),
		},
		Run: func(_ context.Context, _ toolregistry.Scope, args map[string]any) (json.RawMessage, error) {
			calls.Add(1)
			return json.Marshal(map[string]any{"created": args["text"]})
		},
	}
}

func grantWriteTool(t *testing.T, dir string) {
	t.Helper()
	replaceFile(t, filepath.Join(dir, "tool-grants.json"),
		`{"projects":[{"path":"`+dir+`","tools":{"acme.test.note_create":1}}]}`)
}

type blockedBody struct {
	Error   string    `json:"error"`
	Blocked HookBlock `json:"blocked"`
}

func decodeBlocked(t *testing.T, raw []byte) blockedBody {
	t.Helper()
	var body blockedBody
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatal(err)
	}
	return body
}

func (f *fixture) callTool(w LaunchSpec, id string, args string) ToolRefusal {
	f.t.Helper()
	var refusal ToolRefusal
	raw := f.call(http.MethodPost, "/v1/runs/"+w.RunID+"/workers/"+w.ID+"/tools/calls", w.Token,
		toolregistry.Invocation{ID: id, Version: 1, Arguments: json.RawMessage(args)}, http.StatusOK, "")
	_ = json.Unmarshal(raw, &refusal)
	return refusal
}

func handoffInput(anchor string) workspaceHandoffInput {
	return workspaceHandoffInput{Workspace: "workspace", Anchor: anchor, Title: "Handoff", Text: "Check the checkout.", ExpiresAt: time.Now().Add(time.Hour)}
}

// The plan's acceptance check for item 6.6: a veto blocks each hooked
// operation, and each block names the plugin and the reason. Disabling the
// run.start hook through the owner route works although the plugin blocks
// everything it hooks.
func TestVetoHookBlocksEachOperation(t *testing.T) {
	var calls atomic.Int32
	f := hookFixture(t, []toolregistry.Tool{writeTool(&calls)}, guardManifest("fixture.guard",
		veto("fixture.guard.runs.block", "run.start"),
		veto("fixture.guard.tools.block", "tool.call"),
		veto("fixture.guard.commits.block", "commit"),
		veto("fixture.guard.handoffs.block", "handoff"),
	))
	grantWriteTool(t, f.dir)

	run := map[string]string{"project": "example", "path": f.dir, "client": "codex", "task": "plan a feature"}
	blocked := decodeBlocked(t, f.call("POST", "/v1/runs", "", run, http.StatusForbidden, ""))
	if blocked.Blocked.Plugin != "fixture.guard" || blocked.Blocked.Hook != "fixture.guard.runs.block" ||
		blocked.Blocked.Reason != "fixture policy refuses run.start" || blocked.Blocked.Failure != "" ||
		len(blocked.Blocked.Actions) != 0 || !strings.Contains(blocked.Error, "fixture.guard") {
		t.Fatalf("run.start block %+v", blocked)
	}
	select {
	case spec := <-f.p.starts:
		t.Fatalf("a blocked run launched %s", spec.ID)
	default:
	}

	var hooks HookList
	if err := json.Unmarshal(f.call("POST", "/v1/hooks/fixture.guard.runs.block/disable", "", nil, http.StatusOK, ""), &hooks); err != nil {
		t.Fatal(err)
	}
	if i := slices.IndexFunc(hooks.Hooks, func(h HookStatus) bool { return h.ID == "fixture.guard.runs.block" }); i < 0 || !hooks.Hooks[i].Disabled {
		t.Fatalf("disabled hook listed as %+v", hooks.Hooks)
	}
	coordinator := f.run()

	refusal := f.callTool(coordinator, "acme.test.note_create", `{"text":"hello"}`)
	if refusal.Refused.By != "hook" || refusal.Refused.Plugin != "fixture.guard" || refusal.Refused.Hook != "fixture.guard.tools.block" ||
		refusal.Refused.Reason != "fixture policy refuses tool.call" {
		t.Fatalf("tool.call refusal %+v", refusal)
	}
	if calls.Load() != 0 {
		t.Fatal("a blocked write tool ran")
	}

	commit := map[string]any{"message": "Fix login", "files": []string{"login.go"}}
	blocked = decodeBlocked(t, f.call("POST", "/v1/workers/"+coordinator.ID+"/coding/commit", coordinator.Token, commit, http.StatusForbidden, ""))
	if blocked.Blocked.Plugin != "fixture.guard" || blocked.Blocked.Reason != "fixture policy refuses commit" || blocked.Blocked.WorkerID != coordinator.ID {
		t.Fatalf("commit block %+v", blocked)
	}
	// A bad token never reaches a hook: the route refuses it as before.
	f.call("POST", "/v1/workers/"+coordinator.ID+"/coding/commit", "not-a-token", commit, http.StatusUnauthorized, "")

	f.call("POST", "/v1/workers/"+coordinator.ID+"/state", coordinator.Token, map[string]string{"state": "completed"}, 200, "")
	blocked = decodeBlocked(t, f.call("POST", "/v1/network/workspace-handoffs/first", "", handoffInput(coordinator.RunID), http.StatusForbidden, ""))
	if blocked.Blocked.Plugin != "fixture.guard" || blocked.Blocked.Reason != "fixture policy refuses handoff" {
		t.Fatalf("handoff block %+v", blocked)
	}
	f.call("GET", "/v1/network/workspace-handoffs/first", "", nil, http.StatusNotFound, "")

	var list HookBlockList
	if err := json.Unmarshal(f.call("GET", "/v1/hooks/blocks", "", nil, http.StatusOK, ""), &list); err != nil {
		t.Fatal(err)
	}
	var operations []string
	for _, b := range list.Blocks {
		operations = append(operations, string(b.Operation))
	}
	if !slices.Equal(operations, []string{"handoff", "commit", "tool.call", "run.start"}) {
		t.Fatalf("blocks listed %v", operations)
	}
	f.call("GET", "/v1/hooks/blocks", "worker-token", nil, http.StatusForbidden, "")
	f.call("POST", "/v1/hooks/fixture.guard.tools.block/disable", coordinator.Token, nil, http.StatusForbidden, "")

	// A plugin cannot keep the person from disabling it, though its commit
	// hook still blocks; then the commit behaves as before.
	f.call("POST", "/v1/plugins/fixture.guard/disable", "", nil, http.StatusOK, "")
	f.call("POST", "/v1/workers/"+coordinator.ID+"/coding/commit", coordinator.Token, commit, http.StatusConflict, "")
}

// A veto hook that times out, crashes or answers badly blocks the operation,
// and the block offers "Allow once" and "Disable this hook". Allow once lets
// the same operation through one time.
func TestVetoHookFailureFailsClosed(t *testing.T) {
	previous := hookDeadline
	hookDeadline = 500 * time.Millisecond
	t.Cleanup(func() { hookDeadline = previous })
	f := hookFixture(t, nil,
		guardManifest("fixture.slow", veto("fixture.slow.runs.slow", "run.start")),
		guardManifest("fixture.crash", veto("fixture.crash.runs.crash", "run.start")),
		guardManifest("fixture.garble", veto("fixture.garble.runs.garbled", "run.start")),
	)
	run := map[string]string{"project": "example", "path": f.dir, "client": "codex", "task": "plan a feature"}

	// The chain asks in plugin order: crash, garble, slow.
	first := decodeBlocked(t, f.call("POST", "/v1/runs", "", run, http.StatusForbidden, "")).Blocked
	if first.Plugin != "fixture.crash" || first.Failure != plugins.HookUnavailable ||
		!slices.Equal(first.Actions, []string{"allow_once", "disable_hook"}) {
		t.Fatalf("crashed hook block %+v", first)
	}
	// Allow once is single use and only for a failure.
	f.call("POST", "/v1/hooks/blocks/"+first.ID+"/allow-once", "", nil, http.StatusOK, "")
	f.call("POST", "/v1/hooks/blocks/"+first.ID+"/allow-once", "", nil, http.StatusConflict, "")

	second := decodeBlocked(t, f.call("POST", "/v1/runs", "", run, http.StatusForbidden, "")).Blocked
	if second.Plugin != "fixture.garble" || second.Failure != plugins.HookInvalid {
		t.Fatalf("garbled hook block %+v", second)
	}
	f.call("POST", "/v1/hooks/fixture.garble.runs.garbled/disable", "", nil, http.StatusOK, "")

	// The crash pass is spent, so the crashed hook blocks again.
	again := decodeBlocked(t, f.call("POST", "/v1/runs", "", run, http.StatusForbidden, "")).Blocked
	if again.Plugin != "fixture.crash" {
		t.Fatalf("a spent allow-once let the crashed hook pass: %+v", again)
	}
	f.call("POST", "/v1/hooks/fixture.crash.runs.crash/disable", "", nil, http.StatusOK, "")

	started := time.Now()
	slow := decodeBlocked(t, f.call("POST", "/v1/runs", "", run, http.StatusForbidden, "")).Blocked
	if slow.Plugin != "fixture.slow" || slow.Failure != plugins.HookTimeout || time.Since(started) > 1500*time.Millisecond {
		t.Fatalf("slow hook block %+v after %s", slow, time.Since(started))
	}
	f.call("POST", "/v1/hooks/blocks/"+slow.ID+"/allow-once", "", nil, http.StatusOK, "")
	f.call("POST", "/v1/runs", "", run, http.StatusCreated, "")
	f.launched()
	// A different task is a different operation: the pass does not cover it.
	run["task"] = "another task"
	decodeBlocked(t, f.call("POST", "/v1/runs", "", run, http.StatusForbidden, ""))
}

func TestVetoHookAllowOnceMatchesTheOriginalToolCall(t *testing.T) {
	const hook = "fixture.guard.tools.crash"
	tool := echoTool()
	f := hookFixture(t, []toolregistry.Tool{tool}, guardManifest("fixture.guard", veto(hook, "tool.call")))
	grantEcho(t, f.dir, f.dir)
	original, other := f.run(), f.run()

	blockedCall := func(worker LaunchSpec, args string) string {
		t.Helper()
		refusal := f.callTool(worker, tool.Descriptor.ID, args).Refused
		if refusal.By != "hook" || refusal.Hook != hook || refusal.Failure != plugins.HookUnavailable || refusal.Block == "" {
			t.Fatalf("expected a hook failure for %s in run %s, got %+v", args, worker.RunID, refusal)
		}
		return refusal.Block
	}
	const args = `{"text":"original"}`
	blockID := blockedCall(original, args)
	var list HookBlockList
	if err := json.Unmarshal(f.call(http.MethodGet, "/v1/hooks/blocks", "", nil, http.StatusOK, ""), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Blocks) != 1 {
		t.Fatalf("expected one block, got %+v", list.Blocks)
	}
	block := list.Blocks[0]
	if block.ID != blockID || block.RunID != original.RunID || block.WorkerID != original.ID || block.Tool != tool.Descriptor.ID {
		t.Fatalf("block does not identify the original tool call: %+v", block)
	}
	f.call(http.MethodPost, "/v1/hooks/blocks/"+blockID+"/allow-once", "", nil, http.StatusOK, "")

	blockedCall(original, `{"text":"different"}`)
	blockedCall(other, args)

	expectEcho := func(worker LaunchSpec) {
		t.Helper()
		body := f.call(http.MethodPost, "/v1/runs/"+worker.RunID+"/workers/"+worker.ID+"/tools/calls", worker.Token,
			toolregistry.Invocation{ID: tool.Descriptor.ID, Version: 1, Arguments: json.RawMessage(args)}, http.StatusOK, "")
		if string(body) != `{"ok":true}` {
			t.Fatalf("expected the tool result for %s, got %s", worker.RunID, body)
		}
	}
	expectEcho(original)
	blockedCall(original, args)

	f.call(http.MethodPost, "/v1/hooks/"+hook+"/disable", "", nil, http.StatusOK, "")
	expectEcho(f.run())
}

// An observe hook hears how each operation ended, after the caller has its
// answer.
func TestObserveHookHearsTheOutcome(t *testing.T) {
	f := hookFixture(t, nil, guardManifest("fixture.audit",
		map[string]any{"id": "fixture.audit.runs", "operation": "run.start", "mode": "observe"},
	))
	f.run()
	f.call("POST", "/v1/runs", "", map[string]string{"path": "relative", "task": "x"}, http.StatusBadRequest, "")
	deadline := time.Now().Add(5 * time.Second)
	for {
		events := f.route(http.MethodGet, "/v1/plugins/fixture.audit/events", "", nil, http.StatusOK).Events
		if slices.Contains(events, "hook:run.start:completed") && slices.Contains(events, "hook:run.start:failed") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("observer heard %v", events)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// A service with no plugins answers the hooked routes as before and lists no
// hooks.
func TestNoHooksWithoutPlugins(t *testing.T) {
	f := newFixture(t)
	f.run()
	var hooks HookList
	if err := json.Unmarshal(f.call("GET", "/v1/hooks", "", nil, http.StatusOK, ""), &hooks); err != nil || len(hooks.Hooks) != 0 {
		t.Fatalf("hooks %+v, %v", hooks, err)
	}
	f.call("POST", "/v1/hooks/blocks/hb-absent/allow-once", "", nil, http.StatusNotFound, "")
	f.call("POST", "/v1/hooks/Not%20An%20ID/disable", "", nil, http.StatusBadRequest, "")
}
