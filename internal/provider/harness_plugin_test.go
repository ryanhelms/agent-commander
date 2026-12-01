package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"agentcommander/internal/harness"
	"agentcommander/internal/localapi"
	"agentcommander/internal/plugins"
	"agentcommander/internal/service"
)

// installPluginHarness installs a schema 2 plugin from a temporary folder.
// It contributes the harness acme.echo.agent, which wraps a CLI that is not
// installed and ships its own ACP adapter.
func installPluginHarness(t *testing.T, stateDir, version, adapter string) plugins.Record {
	t.Helper()
	src := t.TempDir()
	manifest, err := json.Marshal(map[string]any{
		"schema": 2, "id": "acme.echo", "version": version, "api": "1", "name": "Echo harness",
		"contributes": map[string]any{plugins.HarnessPoint: []any{map[string]any{
			"id": "acme.echo.agent", "name": "Echo", "vendor": "Acme", "accent": "#2DD4BF",
			"binaries": []string{"commander-absent-echo-cli"},
			"acp":      map[string]any{"command": "bin/echo-acp"},
		}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(src, "bin"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, plugins.ManifestName), manifest, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "bin", "echo-acp"), []byte(adapter), 0o700); err != nil {
		t.Fatal(err)
	}
	record, err := plugins.Install(t.Context(), stateDir, src, plugins.InstallOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return record
}

func pluginHarnessLocal(t *testing.T) (*Local, string) {
	t.Helper()
	dir := t.TempDir()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	local, err := New(dir, filepath.Join(dir, "api.sock"), executable)
	if err != nil {
		t.Fatal(err)
	}
	return local, dir
}

func TestPluginHarnessLaunchesThroughTheTrampoline(t *testing.T) {
	local, dir := pluginHarnessLocal(t)
	record := installPluginHarness(t, dir, "1.0.0", "#!/bin/sh\n")
	adapter, err := filepath.EvalSymlinks(filepath.Join(record.Dir(dir), "bin", "echo-acp"))
	if err != nil {
		t.Fatal(err)
	}
	spec := service.LaunchSpec{ID: "w1", RunID: "r1", Role: "coordinator", Path: dir, Client: " ACME.Echo.Agent ", Token: "worker-token"}
	if err := local.CheckClient(spec.Client); err != nil {
		t.Fatal(err)
	}
	j, err := local.prepareLaunch(spec)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{pluginACPCommand, local.stateDir, "acme.echo", "1.0.0", record.Digest, "acme.echo.agent"}
	if j.Harness != "acme.echo.agent" || j.Adapter != adapter || j.RegisteredACP == nil || j.RegisteredACP.Command != local.executable ||
		!slices.Equal(j.RegisteredACP.Args, want) || j.RegisteredEnv != nil || j.Codex != nil || j.SSH != nil || j.FocusedProof {
		t.Fatalf("launch record = %+v %+v", j, j.RegisteredACP)
	}
	config, err := planningConfig(j)
	if err != nil {
		t.Fatal(err)
	}
	// The worker token reaches the adapter only inside the Commander MCP
	// server it is offered, as for every registered ACP profile; the
	// adapter's own process gets a plugin's environment.
	if config.HarnessInstance != "local-profile-acme.echo.agent" || config.Command != local.executable ||
		len(config.MCPServers) != 1 || config.MCPServers[0].Name != "commander" || config.Env["AGENT_COMMANDER_TOKEN"] != "" {
		t.Fatalf("session configuration = %+v", config)
	}
	native := service.NativeSession{HarnessInstance: config.HarnessInstance, SessionID: "s1"}
	if got := local.ProviderHistoryAvailability(native); got != "unavailable" {
		t.Fatalf("history availability = %q", got)
	}
	if reader, err := local.fallbackHistory(native, dir); reader != nil || err != nil {
		t.Fatalf("a plugin's session got a history reader: %v %v", reader, err)
	}

	// An update rebinds: a reattach to the session the old version wrote
	// is refused.
	bound, err := providerBindingFingerprint(j)
	if err != nil {
		t.Fatal(err)
	}
	installPluginHarness(t, dir, "1.0.1", "#!/bin/sh\necho updated\n")
	next, err := local.prepareLaunch(spec)
	if err != nil {
		t.Fatal(err)
	}
	if err := verifyProviderBinding(next, native, bound); err == nil {
		t.Fatal("a reattach across a plugin update was accepted")
	}
}

func TestPluginHarnessCannotTakeAnotherHarnessIdentity(t *testing.T) {
	local, dir := pluginHarnessLocal(t)
	installPluginHarness(t, dir, "1.0.0", "#!/bin/sh\n")
	for _, client := range []string{"claude", " Claude ", "claude code", "codex", "builtin:acme.echo.agent", "gemini", "acme.echo", "acme.echo.other", "acme.echoes.agent"} {
		h, err := local.pluginHarness(client)
		if h != nil || err != nil {
			t.Errorf("client %q reached the plugin's harness: %v", client, err)
		}
	}
	if err := local.CheckAgentClient("acme.echo.agent"); err == nil || !strings.Contains(err.Error(), "explicit local owner launch") {
		t.Fatalf("a coordinator may start the plugin's adapter: %v", err)
	}
	if err := local.CheckCodingClient("acme.echo.agent"); !errors.Is(err, errPluginHarnessCoding) {
		t.Fatalf("coding check = %v", err)
	}
	remote, err := local.planLaunch(service.LaunchSpec{ID: "w1", Path: dir, Client: "acme.echo.agent", Host: "lab-host"})
	if err == nil && remote.registered != nil {
		t.Fatal("a remote host launch ran the plugin's adapter")
	}
}

func TestPluginHarnessRefusedWhileDisabledOrTampered(t *testing.T) {
	local, dir := pluginHarnessLocal(t)
	record := installPluginHarness(t, dir, "1.0.0", "#!/bin/sh\n")
	spec := service.LaunchSpec{ID: "w1", Role: "coordinator", Path: dir, Client: "acme.echo.agent"}
	if _, err := plugins.SetEnabled(dir, "acme.echo", false); err != nil {
		t.Fatal(err)
	}
	if err := local.CheckClient(spec.Client); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("disabled plugin check = %v", err)
	}
	if _, err := local.prepareLaunch(spec); err == nil {
		t.Fatal("a disabled plugin's harness launched")
	}
	if _, err := plugins.SetEnabled(dir, "acme.echo", true); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(record.Dir(dir), "bin", "echo-acp"), []byte("#!/bin/sh\necho swapped\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := local.prepareLaunch(spec); err == nil || !strings.Contains(err.Error(), "digest") {
		t.Fatalf("a tampered package launched: %v", err)
	}
}

type harnessFixtureLauncher struct {
	*Local
	launched chan service.LaunchSpec
}

func (l harnessFixtureLauncher) Launch(_ context.Context, spec service.LaunchSpec) error {
	l.launched <- spec
	return nil
}

func TestPluginHarnessWorkerRequiresExplicitOwnerLaunch(t *testing.T) {
	local, dir := pluginHarnessLocal(t)
	installPluginHarness(t, dir, "1.0.0", "#!/bin/sh\n")
	launcher := harnessFixtureLauncher{Local: local, launched: make(chan service.LaunchSpec, 2)}
	handler, err := service.New(dir, launcher)
	if err != nil {
		t.Fatal(err)
	}
	post := func(path, token string, body map[string]string) *httptest.ResponseRecorder {
		t.Helper()
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(raw))
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		return w
	}
	launch := func() service.LaunchSpec {
		t.Helper()
		select {
		case spec := <-launcher.launched:
			return spec
		case <-time.After(3 * time.Second):
			t.Fatal("the owner launch did not reach the launcher")
			return service.LaunchSpec{}
		}
	}
	const client = "acme.echo.agent"
	response := post("/v1/runs", "", map[string]string{"path": t.TempDir(), "task": "start", "client": client})
	if response.Code != http.StatusCreated {
		t.Fatalf("owner run request: %d %s", response.Code, response.Body)
	}
	coordinator := launch()
	path := "/v1/runs/" + coordinator.RunID + "/workers"
	body := map[string]string{"name": "Fixture worker", "task": "delegate", "client": client}
	response = post(path, coordinator.Token, body)
	if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), "explicit local owner launch") {
		t.Fatalf("agent delegation to the plugin harness: %d %s", response.Code, response.Body)
	}

	response = post(path, "", body)
	if response.Code != http.StatusCreated {
		t.Fatalf("owner delegation to the plugin harness: %d %s", response.Code, response.Body)
	}
	worker := launch()
	if worker.Role != "worker" || worker.ParentID != coordinator.ID || worker.Client != client {
		t.Fatalf("unexpected worker launch: role=%q parent=%q client=%q", worker.Role, worker.ParentID, worker.Client)
	}
	if _, err := local.prepareLaunch(worker); err != nil {
		t.Fatalf("prepare plugin worker launch: %v", err)
	}
}

// echoAdapterSource is a stock ACP v1 adapter. It records its environment,
// working directory and process ID, then answers each prompt.
const echoAdapterSource = `#!/usr/bin/env node
import {writeFileSync} from 'node:fs'
import {createInterface} from 'node:readline'
const write = message => console.log(JSON.stringify({jsonrpc:'2.0', ...message}))
writeFileSync(process.env.AGENT_COMMANDER_PLUGIN_DATA + '/adapter.json', JSON.stringify({pid: process.pid, cwd: process.cwd(), env: process.env}))
for await (const line of createInterface({input: process.stdin})) {
  const call = JSON.parse(line)
  if (call.id === undefined) continue
  switch (call.method) {
    case 'initialize':
      write({id: call.id, result: {protocolVersion: 1, agentCapabilities: {}}})
      break
    case 'session/new':
      write({id: call.id, result: {sessionId: 'echo-' + process.pid}})
      break
    case 'session/prompt':
      write({method: 'session/update', params: {sessionId: call.params.sessionId, update: {sessionUpdate: 'agent_message_chunk',
        content: {type: 'text', text: 'ECHO_FIXTURE_REPLY ' + call.params.prompt[0].text + '\n'}}}})
      write({id: call.id, result: {stopReason: 'end_turn'}})
      break
    default:
      write({id: call.id, error: {code: -32601, message: 'unsupported'}})
  }
}
`

// TestFixturePluginHarnessStartsASession is the item's acceptance check: a
// fixture plugin's harness appears under Available and starts a session,
// with a plugin's environment, and its adapter stops when the plugin is
// disabled. It runs in its own tmux server under a temporary directory.
func TestFixturePluginHarnessStartsASession(t *testing.T) {
	if os.Getenv("AGENT_COMMANDER_TEST_INTEGRATION") != "1" {
		t.Skip("set AGENT_COMMANDER_TEST_INTEGRATION=1 for an isolated tmux session")
	}
	if _, err := TmuxExecutable(); err != nil {
		t.Skip(err)
	}
	if _, err := executablePath("node", "AGENT_COMMANDER_NODE"); err != nil {
		t.Skip(err)
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp("/tmp", "ac-plugin-harness-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	t.Setenv("TMUX_TMPDIR", dir)
	t.Setenv("AGENT_COMMANDER_TOKEN", "must-not-leak")
	t.Setenv("FIXTURE_SECRET", "must-not-leak")
	record := installPluginHarness(t, dir, "1.0.0", echoAdapterSource)
	checkout := filepath.Join(dir, "checkout")
	if err := os.Mkdir(checkout, 0o700); err != nil {
		t.Fatal(err)
	}

	socket := filepath.Join(dir, "api.sock")
	local, err := New(dir, socket, executable)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if tmux, err := TmuxExecutable(); err == nil {
			_ = exec.Command(tmux, "-L", local.label, "kill-server").Run()
		}
	})
	host := plugins.NewHost(dir)
	t.Cleanup(host.Close)
	handler, err := service.NewWithTools(dir, local, service.ToolSource{Plugins: host})
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: handler}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })
	client := &api{localapi.New(socket, "")}

	harnessStatus := func() (harness.Status, bool) {
		var list struct{ Harnesses []harness.Status }
		if err := client.request("GET", "/v1/harnesses", nil, &list); err != nil {
			t.Fatal(err)
		}
		for _, s := range list.Harnesses {
			if s.ID == "acme.echo.agent" {
				return s, true
			}
		}
		return harness.Status{}, false
	}
	status, listed := harnessStatus()
	if !listed || status.Installed || !status.ACP.Installed || status.RunBlocker != "" || status.Plugin != "acme.echo" ||
		status.Accent != "#2DD4BF" || status.Install.Available || status.Login.Available {
		t.Fatalf("the fixture harness is not under Available, ready to run: listed=%v %+v", listed, status)
	}

	var run service.Run
	if err := client.request("POST", "/v1/runs", map[string]string{"path": checkout, "task": "hello", "client": "acme.echo.agent"}, &run); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = local.Stop(context.Background(), run.CoordinatorID) })
	var coordinator *service.Worker
	for deadline := time.Now().Add(20 * time.Second); coordinator == nil; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the coordinator did not answer: %+v", run.Workers)
		}
		if err := client.request("GET", "/v1/runs/"+run.ID, nil, &run); err != nil {
			t.Fatal(err)
		}
		for _, w := range run.Workers {
			if w.ID == run.CoordinatorID && w.State == "failed" {
				t.Fatalf("runner failed: %s\n%s", w.Error, w.Output)
			}
			if w.ID == run.CoordinatorID && strings.Contains(w.Output, "ECHO_FIXTURE_REPLY hello") {
				coordinator = w
			}
		}
	}
	if coordinator.NativeSession == nil || coordinator.NativeSession.HarnessInstance != "local-profile-acme.echo.agent" {
		t.Fatalf("native session = %+v", coordinator.NativeSession)
	}

	raw, err := os.ReadFile(filepath.Join(record.DataDir(dir), "adapter.json"))
	if err != nil {
		t.Fatal(err)
	}
	var started struct {
		PID int
		CWD string
		Env map[string]string
	}
	if err := json.Unmarshal(raw, &started); err != nil {
		t.Fatal(err)
	}
	resolvedCheckout, _ := filepath.EvalSymlinks(checkout)
	if started.CWD != resolvedCheckout || started.Env["HOME"] != record.DataDir(dir) || started.Env["AGENT_COMMANDER_PLUGIN_ID"] != "acme.echo" {
		t.Fatalf("adapter started in %s with HOME %s", started.CWD, started.Env["HOME"])
	}
	for name, value := range started.Env {
		if value == "must-not-leak" || name == "AGENT_COMMANDER_SOCKET" || name == "AGENT_COMMANDER_WORKER_ID" || name == "AGENT_COMMANDER_TOKEN" {
			t.Errorf("%s reached the adapter's environment", name)
		}
	}

	if _, err := plugins.SetEnabled(dir, "acme.echo", false); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(10 * time.Second); syscall.Kill(started.PID, 0) == nil; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("adapter process " + strconv.Itoa(started.PID) + " kept running after its plugin was disabled")
		}
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		if _, listed := harnessStatus(); !listed {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the disabled plugin's harness is still listed")
		}
	}
	if err := client.request("POST", "/v1/runs", map[string]string{"path": checkout, "task": "again", "client": "acme.echo.agent"}, &run); err == nil {
		t.Fatal("a run started with a disabled plugin's harness")
	}
}
