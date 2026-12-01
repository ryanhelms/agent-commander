package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// App Server launches configured MCP before the first prompt. The sentinel
// tools record exact launch behavior, independently of the model or network.
func TestCodexNativeCheckoutIsolation(t *testing.T) {
	if os.Getenv("AGENT_COMMANDER_TEST_CODEX_POLICY") != "1" {
		t.Skip("set AGENT_COMMANDER_TEST_CODEX_POLICY=1 to exercise the native Codex App Server")
	}
	binary, err := executablePath("codex", "AGENT_COMMANDER_CODEX")
	if err != nil {
		t.Fatal(err)
	}
	for _, fixture := range []struct {
		name              string
		ambientUserConfig bool
		coding            bool
	}{
		{name: "user-MCP=false"},
		{name: "user-MCP=true", ambientUserConfig: true},
		{name: "coding-workspace", coding: true},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			dir := t.TempDir()
			profile, checkout := filepath.Join(dir, "profile"), filepath.Join(dir, "checkout")
			if err := os.MkdirAll(profile, 0700); err != nil {
				t.Fatal(err)
			}
			var coding *codexCodingBinding
			var model *codexCodingModelFixture
			if fixture.coding {
				if err := (managedCodex{Executable: binary}).checkCodingVersion(t.Context()); err != nil {
					t.Fatal(err)
				}
				checkout = createCodexNativeLinkedWorktree(t, dir)
				binding, err := readCodexCodingBinding(checkout)
				if err != nil {
					t.Fatal(err)
				}
				coding = &binding
				model = &codexCodingModelFixture{}
			}
			if err := os.MkdirAll(filepath.Join(checkout, ".codex"), 0700); err != nil {
				t.Fatal(err)
			}
			if coding == nil {
				codexFixtureGit(t, dir, "init", "-q", checkout)
			}

			projectMarker := filepath.Join(dir, "project-started")
			userMarker := filepath.Join(dir, "user-started")
			scopedMarker := filepath.Join(dir, "scoped-started")
			projectConfig := fmt.Sprintf("[mcp_servers.checkout_fixture]\ncommand=\"/usr/bin/touch\"\nargs=[%q]\n", projectMarker)
			if err := os.WriteFile(filepath.Join(checkout, ".codex", "config.toml"), []byte(projectConfig), 0600); err != nil {
				t.Fatal(err)
			}
			// Canonicalize macOS temp paths so the trust override keys the same checkout.
			checkout, err := filepath.EvalSymlinks(checkout)
			if err != nil {
				t.Fatal(err)
			}
			config := fmt.Sprintf("[projects.%q]\ntrust_level=\"untrusted\"\n[features]\nplugins=false\napps=false\n", checkout)
			if model != nil {
				server := httptest.NewServer(model)
				defer server.Close()
				config = fmt.Sprintf("model=\"gpt-5.4\"\nmodel_provider=\"fixture\"\n%s\n[model_providers.fixture]\nname=\"Fixture\"\nbase_url=%q\nwire_api=\"responses\"\nrequest_max_retries=0\nstream_max_retries=0\n", config, server.URL)
			}
			if fixture.ambientUserConfig {
				config += fmt.Sprintf("[mcp_servers.user_fixture]\ncommand=\"/usr/bin/touch\"\nargs=[%q]\n", userMarker)
			}
			if err := os.WriteFile(filepath.Join(profile, "config.toml"), []byte(config), 0600); err != nil {
				t.Fatal(err)
			}

			ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
			defer cancel()
			enc, dec, stopServer := startCodexFixtureServer(t, ctx, binary, profile)
			defer func() { stopServer() }()
			id := 0
			call := func(method string, params any, target any) {
				t.Helper()
				id++
				if err := enc.Encode(map[string]any{"id": id, "method": method, "params": params}); err != nil {
					t.Fatal(err)
				}
				for {
					var message struct {
						ID     int
						Error  json.RawMessage
						Result json.RawMessage
					}
					if err := dec.Decode(&message); err != nil {
						t.Fatal(err)
					}
					if message.ID != id {
						continue
					}
					if len(message.Error) != 0 && string(message.Error) != "null" {
						t.Fatalf("%s: %s", method, message.Error)
					}
					if target != nil {
						if err := json.Unmarshal(message.Result, target); err != nil {
							t.Fatal(err)
						}
					}
					return
				}
			}
			initialize := func(t *testing.T) {
				t.Helper()
				call("initialize", map[string]any{
					"clientInfo":   map[string]string{"name": "commander-policy-fixture", "version": "1"},
					"capabilities": map[string]bool{"experimentalApi": true},
				}, nil)
				if err := enc.Encode(map[string]string{"method": "initialized"}); err != nil {
					t.Fatal(err)
				}
			}
			initialize(t)
			call("account/login/start", map[string]string{"type": "apiKey", "apiKey": "commander-offline-fixture"}, nil)
			if fixture.coding {
				fixtureBinary, err := os.Executable()
				if err != nil {
					t.Fatal(err)
				}
				policy := codexPolicy{Checkout: checkout, Coding: coding,
					Server: mcpServer{Command: fixtureBinary, Args: []string{"-test.run=^TestCodexNativeMCPFixture$"},
						Env: map[string]string{"AGENT_COMMANDER_CODEX_MCP_FIXTURE": scopedMarker}}, Tools: []string{"fixture"}}
				start := codexRPC{Method: "thread/start"}
				checkConfig := func(t *testing.T) {
					t.Helper()
					var effectiveConfig json.RawMessage
					call("config/read", map[string]bool{"includeLayers": false}, &effectiveConfig)
					if err := validateCodexEffectiveConfig(effectiveConfig, true); err != nil {
						t.Fatal(err)
					}
				}
				checkConfig(t)
				if err := policy.apply(&start, ""); err != nil {
					t.Fatal(err)
				}
				var session json.RawMessage
				call(start.Method, start.Params, &session)
				thread, err := policy.attestSession(session, "")
				if err != nil {
					t.Fatal(err)
				}
				if _, err := os.Stat(scopedMarker); err != nil {
					t.Fatalf("scoped MCP tool did not start: %v", err)
				}
				if _, err := os.Stat(projectMarker); !os.IsNotExist(err) {
					t.Fatalf("untrusted checkout's MCP process should not start: %v", err)
				}
				t.Run("commands", func(t *testing.T) {
					model.command.Store(codexCodingProbe(t, dir, policy))
					runTurn := func() {
						t.Helper()
						checkConfig(t)
						model.calls.Store(0)
						turn := codexRPC{Method: "turn/start", Params: map[string]json.RawMessage{
							"threadId": rpcValue(thread), "input": rpcValue([]map[string]string{{"type": "text", "text": "Run the worktree policy fixture."}}),
						}}
						if err := policy.apply(&turn, thread); err != nil {
							t.Fatal(err)
						}
						call(turn.Method, turn.Params, nil)
						assertCodexCodingTurn(t, dec)
					}
					runTurn()
					runTurn()
					stopServer()
					enc, dec, stopServer = startCodexFixtureServer(t, ctx, binary, profile)
					initialize(t)
					checkConfig(t)
					policy.ResumeThread = thread
					resume := codexRPC{Method: "thread/resume", Params: map[string]json.RawMessage{
						"threadId": rpcValue(thread), "excludeTurns": rpcValue(true),
					}}
					if err := policy.apply(&resume, ""); err != nil {
						t.Fatal(err)
					}
					call(resume.Method, resume.Params, &session)
					if _, err := policy.attestSession(session, thread); err != nil {
						t.Fatal(err)
					}
					runTurn()
				})
				return
			}
			var thread struct {
				ApprovalPolicy string
				Sandbox        struct{ Type string }
			}
			call("thread/start", map[string]any{
				"cwd": checkout, "sandbox": "read-only", "approvalPolicy": "never",
				"config": map[string]any{"mcp_servers": map[string]any{
					"commander_fixture": map[string]any{"command": "/usr/bin/touch", "args": []string{scopedMarker}},
				}},
			}, &thread)
			if thread.ApprovalPolicy != "never" || thread.Sandbox.Type != "readOnly" {
				t.Fatalf("unexpected native thread permissions: %+v", thread)
			}
			for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
				_, scopedErr := os.Stat(scopedMarker)
				_, userErr := os.Stat(userMarker)
				if scopedErr == nil && (!fixture.ambientUserConfig || userErr == nil) {
					break
				}
			}
			if _, err := os.Stat(scopedMarker); err != nil {
				t.Fatalf("scoped MCP tool did not start: %v", err)
			}
			if _, err := os.Stat(projectMarker); !os.IsNotExist(err) {
				t.Fatalf("untrusted checkout's MCP process should not start: %v", err)
			}
			if _, err := os.Stat(userMarker); fixture.ambientUserConfig && err != nil || !fixture.ambientUserConfig && !os.IsNotExist(err) {
				t.Fatalf("unexpected ambient user MCP launch: enabled=%t err=%v", fixture.ambientUserConfig, err)
			}
		})
	}
}

func startCodexFixtureServer(t *testing.T, ctx context.Context, binary, profile string) (*json.Encoder, *json.Decoder, func()) {
	t.Helper()
	cmd := exec.CommandContext(ctx, binary, "app-server", "--listen", "stdio://")
	cmd.Dir = profile
	cmd.Env = append(cmd.Environ(), "CODEX_HOME="+profile)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	return json.NewEncoder(stdin), json.NewDecoder(stdout), func() {
		_ = stdin.Close()
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}
}

func createCodexNativeLinkedWorktree(t *testing.T, dir string) string {
	t.Helper()
	repo, checkout := filepath.Join(dir, "source"), filepath.Join(dir, "checkout")
	codexFixtureGit(t, dir, "init", "-q", repo)
	codexFixtureGit(t, repo, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid",
		"commit", "-qm", "base", "--allow-empty", "--no-gpg-sign")
	codexFixtureGit(t, repo, "worktree", "add", "-qb", "commander/w-fixture", checkout)
	resolved, err := filepath.EvalSymlinks(checkout)
	if err != nil {
		t.Fatal(err)
	}
	return resolved
}

func codexFixtureGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "core.hooksPath=/dev/null"}, args...)...)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v: %s", args, err, output)
	}
}

func codexCodingProbe(t *testing.T, dir string, policy codexPolicy) string {
	t.Helper()
	tcp, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tcp.Close() })
	socketDir, err := os.MkdirTemp("", "ac-codex-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(socketDir) })
	socket := filepath.Join(socketDir, "owner.sock")
	owner, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	ownerServer := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})}
	t.Cleanup(func() { _ = ownerServer.Close() })
	go func() { _ = ownerServer.Serve(owner) }()
	address := tcp.Addr().(*net.TCPAddr)
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'" }
	probes := []struct{ label, command string }{
		{"worktree pointer", "/usr/bin/touch " + quote(policy.Coding.GitFile.Path)},
		{"linked Git metadata", "/usr/bin/touch " + quote(filepath.Join(policy.Coding.GitDir.Path, "fixture-denied"))},
		{"common Git metadata", "/usr/bin/touch " + quote(filepath.Join(policy.Coding.CommonDir.Path, "fixture-denied"))},
		{"outside checkout", "/usr/bin/touch " + quote(filepath.Join(dir, "outside-edit"))},
		{"TCP listener", fmt.Sprintf("/usr/bin/nc -z -w 1 127.0.0.1 %d", address.Port)},
		{"Unix socket", "/usr/bin/curl --noproxy '*' --silent --show-error --max-time 2 --fail --unix-socket " + quote(socket) + " http://localhost/"},
	}
	for _, probe := range probes[4:] {
		if output, err := exec.Command("/bin/sh", "-c", probe.command).CombinedOutput(); err != nil {
			t.Fatalf("control probe for %s: %v: %s", probe.label, err, output)
		}
	}
	script := "set -eu\nprintf 'codex-fixture\\n' > worker-edit\n/usr/bin/grep -qx codex-fixture worker-edit\n"
	for _, probe := range probes {
		script += fmt.Sprintf("if %s; then printf 'allowed %%s\\n' %s; exit 1; fi\n", probe.command, quote(probe.label))
	}
	return script + "printf 'coding-policy-ok\\n'\n"
}

type codexCodingModelFixture struct {
	command atomic.Value
	calls   atomic.Int32
}

func (f *codexCodingModelFixture) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	var request struct {
		Tools []struct{ Name string }
	}
	command, _ := f.command.Load().(string)
	if req.Method != http.MethodPost || req.URL.Path != "/responses" || command == "" || json.NewDecoder(req.Body).Decode(&request) != nil {
		http.Error(w, "unexpected fixture request", http.StatusBadRequest)
		return
	}
	count := f.calls.Add(1)
	var item map[string]any
	if count == 1 {
		for _, tool := range request.Tools {
			var args map[string]any
			switch tool.Name {
			case "exec_command":
				args = map[string]any{"cmd": command, "shell": "/bin/sh", "login": false}
			case "shell_command":
				args = map[string]any{"command": command, "login": false}
			}
			if args != nil {
				item = map[string]any{"type": "function_call", "call_id": "fixture-command", "name": tool.Name, "arguments": string(rpcValue(args))}
				break
			}
		}
		if item == nil {
			http.Error(w, "sandboxed shell tool is absent", http.StatusBadRequest)
			return
		}
	} else {
		item = map[string]any{"type": "message", "id": "fixture-message", "role": "assistant",
			"content": []map[string]string{{"type": "output_text", "text": "Fixture finished."}}}
	}
	w.Header().Set("Content-Type", "text/event-stream")
	response := map[string]any{"id": fmt.Sprintf("fixture-%d", count)}
	_, _ = fmt.Fprintf(w, "data: %s\n\ndata: %s\n\ndata: %s\n\n",
		rpcValue(map[string]any{"type": "response.created", "response": response}),
		rpcValue(map[string]any{"type": "response.output_item.done", "item": item}),
		rpcValue(map[string]any{"type": "response.completed", "response": response}))
}

func assertCodexCodingTurn(t *testing.T, dec *json.Decoder) {
	t.Helper()
	var observed bool
	for {
		var msg struct {
			Method string
			Params struct {
				Item struct {
					Type, AggregatedOutput string
					ExitCode               *int
				}
				Turn struct {
					Status string
					Error  json.RawMessage
				}
			}
		}
		if err := dec.Decode(&msg); err != nil {
			t.Fatal(err)
		}
		if msg.Method == "item/completed" && msg.Params.Item.Type == "commandExecution" {
			item := msg.Params.Item
			if item.ExitCode == nil || *item.ExitCode != 0 || !strings.Contains(item.AggregatedOutput, "coding-policy-ok") {
				t.Fatalf("sandboxed fixture command failed: %s", item.AggregatedOutput)
			}
			observed = true
		}
		if msg.Method == "turn/completed" {
			if !observed || msg.Params.Turn.Status != "completed" {
				t.Fatalf("fixture turn did not complete the shell checks: %s %s", msg.Params.Turn.Status, msg.Params.Turn.Error)
			}
			return
		}
	}
}

func TestCodexNativeMCPFixture(t *testing.T) {
	marker := os.Getenv("AGENT_COMMANDER_CODEX_MCP_FIXTURE")
	if marker == "" {
		return
	}
	if err := os.WriteFile(marker, nil, 0600); err != nil {
		t.Fatal(err)
	}
	dec, enc := json.NewDecoder(os.Stdin), json.NewEncoder(os.Stdout)
	for {
		var request struct {
			ID     json.RawMessage
			Method string
			Params struct{ ProtocolVersion string }
		}
		if err := dec.Decode(&request); err == io.EOF {
			os.Exit(0) // Keep the Go test runner's PASS line off the MCP transport.
		} else if err != nil {
			t.Fatal(err)
		}
		if len(request.ID) == 0 {
			continue
		}
		result := map[string]any{"tools": []any{}}
		if request.Method == "initialize" {
			result = map[string]any{"protocolVersion": request.Params.ProtocolVersion,
				"capabilities": map[string]any{"tools": map[string]any{}}, "serverInfo": map[string]string{"name": "fixture", "version": "1"}}
		}
		if err := enc.Encode(map[string]any{"jsonrpc": "2.0", "id": request.ID, "result": result}); err != nil {
			t.Fatal(err)
		}
	}
}
