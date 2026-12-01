package service

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"agentcommander/internal/plugins"
	"agentcommander/internal/toolregistry"
	pluginapi "agentcommander/plugin-api"
)

func echoTool() toolregistry.Tool {
	return toolregistry.Tool{
		Descriptor: toolregistry.Descriptor{
			ID: "acme.test.echo", Version: 1, Action: toolregistry.Read,
			Description: "Echo.", InputSchema: json.RawMessage(`{"type":"object"}`),
		},
		Run: func(context.Context, toolregistry.Scope, map[string]any) (json.RawMessage, error) {
			return json.RawMessage(`{"ok":true}`), nil
		},
	}
}

// replaceFile writes a file the way another process would: a new file
// renamed over the old one.
func replaceFile(t *testing.T, path, content string) {
	t.Helper()
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, path); err != nil {
		t.Fatal(err)
	}
}

func grantEcho(t *testing.T, dir, project string) {
	t.Helper()
	replaceFile(t, filepath.Join(dir, "tool-grants.json"),
		`{"projects":[{"path":"`+project+`","tools":{"acme.test.echo":1}}]}`)
}

func newToolFixture(t *testing.T, tools ...toolregistry.Tool) *fixture {
	t.Helper()
	f := &fixture{t: t, dir: t.TempDir(), p: recorder{make(chan LaunchSpec, 10), make(chan string, 10)}}
	var err error
	if f.api, err = New(f.dir, f.p, tools...); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *fixture) scopedTools(w LaunchSpec) []string {
	f.t.Helper()
	var body struct{ Tools []toolregistry.Descriptor }
	if err := json.Unmarshal(f.call(http.MethodGet, "/v1/runs/"+w.RunID+"/workers/"+w.ID+"/tools", w.Token, nil, http.StatusOK, ""), &body); err != nil {
		f.t.Fatal(err)
	}
	ids := []string{}
	for _, d := range body.Tools {
		ids = append(ids, d.ID)
	}
	return ids
}

func (f *fixture) callEcho(w LaunchSpec, code int) {
	f.t.Helper()
	f.call(http.MethodPost, "/v1/runs/"+w.RunID+"/workers/"+w.ID+"/tools/calls", w.Token,
		toolregistry.Invocation{ID: "acme.test.echo", Version: 1, Arguments: json.RawMessage(`{}`)}, code, "")
}

// The plan's acceptance check for item 1.3: a grant written by another
// process while the service runs reaches the next coordinator, and a running
// coordinator keeps the tools it started with.
func TestGrantBindsForTheNextCoordinator(t *testing.T) {
	f := newToolFixture(t, echoTool())
	before := f.run()
	if ids := f.scopedTools(before); len(ids) != 0 {
		t.Fatalf("nothing granted, listed %v", ids)
	}

	grantEcho(t, f.dir, f.dir)
	granted := f.run()
	if ids := f.scopedTools(granted); !slices.Equal(ids, []string{"acme.test.echo"}) {
		t.Fatalf("coordinator started after the grant lists %v", ids)
	}
	f.callEcho(granted, http.StatusOK)
	if ids := f.scopedTools(before); len(ids) != 0 {
		t.Fatalf("coordinator started before the grant lists %v", ids)
	}
	f.callEcho(before, http.StatusForbidden)

	replaceFile(t, filepath.Join(f.dir, "tool-grants.json"), `{"projects":[]}`)
	after := f.run()
	if ids := f.scopedTools(after); len(ids) != 0 {
		t.Fatalf("coordinator started after the revoke lists %v", ids)
	}
	if ids := f.scopedTools(granted); !slices.Equal(ids, []string{"acme.test.echo"}) {
		t.Fatalf("a revoke took the tool from a running coordinator: %v", ids)
	}
	f.callEcho(granted, http.StatusOK)
}

// A file that does not parse, or names a checkout that is gone, keeps the
// tools already bound. The next good file binds.
func TestBadGrantFileKeepsBoundTools(t *testing.T) {
	f := newToolFixture(t, echoTool())
	grantEcho(t, f.dir, f.dir)
	granted := f.run()
	for _, bad := range []struct {
		file string
		// The Plugins page reads the file too, and can't list a file that
		// does not parse.
		page int
	}{
		{`{"projects":[{"path":"` + f.dir, http.StatusServiceUnavailable},
		{`{"projects":[{"path":"` + filepath.Join(f.dir, "gone") + `","tools":{"acme.test.echo":1}}]}`, http.StatusOK},
	} {
		replaceFile(t, filepath.Join(f.dir, "tool-grants.json"), bad.file)
		next := f.run()
		if ids := f.scopedTools(next); !slices.Equal(ids, []string{"acme.test.echo"}) {
			t.Fatalf("after %q, a new coordinator lists %v", bad.file, ids)
		}
		f.callEcho(granted, http.StatusOK)
		body := f.call(http.MethodGet, "/v1/plugins", "", nil, bad.page, "")
		if list := decodePlugins(t, body); bad.page == http.StatusOK && (list.LoadError == "" || list.RestartRequired) {
			t.Fatalf("after %q, the Plugins page shows %s", bad.file, body)
		}
	}
	replaceFile(t, filepath.Join(f.dir, "tool-grants.json"), `{"projects":[]}`)
	if ids := f.scopedTools(f.run()); len(ids) != 0 {
		t.Fatalf("the fixed file did not bind: %v", ids)
	}
	if list := decodePlugins(t, f.call(http.MethodGet, "/v1/plugins", "", nil, http.StatusOK, "")); list.LoadError != "" {
		t.Fatalf("load error kept after a good file: %q", list.LoadError)
	}
}

func TestEndedCoordinatorReleasesItsTools(t *testing.T) {
	dir := t.TempDir()
	binding, err := newToolBinding(dir, ToolSource{Compiled: []toolregistry.Tool{echoTool()}})
	if err != nil {
		t.Fatal(err)
	}
	binding.pin("w-running")
	binding.pin("w-ended")
	grantEcho(t, dir, dir)
	binding.refresh()
	binding.dropPins(map[string]bool{"w-running": true})
	if len(binding.pins) != 1 || binding.pins["w-running"] == nil {
		t.Fatalf("pins = %v", binding.pins)
	}
	if binding.forWorker("w-running") == binding.current.registry {
		t.Fatal("the running coordinator moved to the new binding")
	}
}

func TestCoordinatorPinsCurrentToolsAfterCommit(t *testing.T) {
	dir := t.TempDir()
	binding, err := newToolBinding(dir, ToolSource{Compiled: []toolregistry.Tool{echoTool()}})
	if err != nil {
		t.Fatal(err)
	}
	s := newSectionTestService(nil)
	s.path = filepath.Join(dir, "state.json")
	s.tools = binding
	initial := binding.current
	// Publish a new generation between the endpoint mutation and its commit
	// callback, as a concurrent tool refresh can do during the state write.
	s.stateCommitted = func() {
		grantEcho(t, dir, dir)
		binding.refresh()
	}
	api := fixture{t: t, api: s.handle(s.createRun)}
	request := map[string]string{"path": dir, "task": "Plan", "client": "codex"}

	if err := os.Mkdir(s.path, 0700); err != nil {
		t.Fatal(err)
	}
	api.call("POST", "/v1/runs", "", request, http.StatusInternalServerError, "")
	if len(binding.pins) != 0 {
		t.Fatal("failed reservation pinned a tool generation")
	}
	if err := os.Remove(s.path); err != nil {
		t.Fatal(err)
	}
	var run Run
	if err := json.Unmarshal(api.call("POST", "/v1/runs", "", request, http.StatusCreated, ""), &run); err != nil {
		t.Fatal(err)
	}
	if binding.current == initial || binding.pins[run.CoordinatorID] != binding.current {
		t.Fatal("coordinator pinned the generation from before durable acceptance")
	}
}

// With a plugin host, as agentctl serve runs it, an install or removal made
// by the CLI reaches the contribution stream and the Plugins page without a
// request, a bad file in between changes nothing, and a removed plugin's
// supervisor goes once nothing uses it.
func TestPluginInstallAndRemoveBindLive(t *testing.T) {
	previous := toolPollInterval
	toolPollInterval = 20 * time.Millisecond
	t.Cleanup(func() { toolPollInterval = previous })
	dir := t.TempDir()
	host := plugins.NewHost(dir)
	t.Cleanup(host.Close)
	api, err := NewWithTools(dir, nil, ToolSource{Plugins: host})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(api)
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	request, _ := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/v1/plugins/contributions/events", nil)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	frames := bufio.NewScanner(response.Body)
	next := func() pluginapi.ContributionSnapshot {
		t.Helper()
		for frames.Scan() {
			if data, ok := strings.CutPrefix(frames.Text(), "data: "); ok {
				return thirdParty(decodeSnapshot(t, []byte(data)))
			}
		}
		t.Fatalf("stream ended: %v", frames.Err())
		return pluginapi.ContributionSnapshot{}
	}
	if first := next(); len(first.Contributions) != 0 {
		t.Fatalf("first frame %+v", first)
	}

	installFakePlugin(t, dir)
	if added := next(); len(added.Contributions) != 2 || added.Contributions[0].Owner != "acme.mqtt" {
		t.Fatalf("after install %+v", added)
	}
	f := &fixture{t: t, api: api}
	list := decodePlugins(t, f.call(http.MethodGet, "/v1/plugins", "", nil, http.StatusOK, ""))
	if len(list.Plugins) != 1 || !list.Plugins[0].Loaded || list.RestartRequired {
		t.Fatalf("after install the Plugins page shows %+v", list)
	}
	if host.Running() != 1 {
		t.Fatalf("running = %d after install", host.Running())
	}

	// A half-written installed.json changes nothing that is bound.
	replaceFile(t, filepath.Join(plugins.Root(dir), "installed.json"), `{"schema":2,"plugins":[{"id":"acme.mqtt"`)
	time.Sleep(10 * toolPollInterval)
	if kept := thirdParty(decodeSnapshot(t, f.call(http.MethodGet, "/v1/plugins/contributions", "", nil, http.StatusOK, ""))); len(kept.Contributions) != 2 {
		t.Fatalf("a bad installed.json withdrew contributions: %+v", kept)
	}
	if host.Running() != 1 {
		t.Fatalf("running = %d after a bad installed.json", host.Running())
	}
	f.call(http.MethodGet, "/v1/health", "", nil, http.StatusOK, "")

	replaceFile(t, filepath.Join(plugins.Root(dir), "installed.json"), `{"schema":2,"plugins":[]}`)
	if gone := next(); len(gone.Contributions) != 0 {
		t.Fatalf("after remove %+v", gone)
	}
	deadline := time.Now().Add(5 * time.Second)
	for host.Running() != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("running = %d after remove", host.Running())
		}
		time.Sleep(10 * time.Millisecond)
	}
	list = decodePlugins(t, f.call(http.MethodGet, "/v1/plugins", "", nil, http.StatusOK, ""))
	if len(list.Plugins) != 0 || list.RestartRequired {
		t.Fatalf("after remove the Plugins page shows %+v", list)
	}
}
