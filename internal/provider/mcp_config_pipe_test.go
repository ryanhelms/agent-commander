package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"agentcommander/internal/localapi"
	"agentcommander/internal/service"
)

func TestMCPConfigPipeHelper(t *testing.T) {
	mode := os.Getenv("COMMANDER_TEST_CONFIG_PIPE")
	if mode == "" {
		return
	}
	data, err := os.ReadFile("/dev/fd/3")
	if err != nil {
		os.Exit(2)
	}
	if mode == "capture" {
		if _, err := os.Stdout.Write(data); err != nil {
			os.Exit(3)
		}
		os.Exit(0)
	}
	var config mcpConfig
	if mode != "legacy" || json.Unmarshal(data, &config) != nil || config.Servers["commander"].Env["AGENT_COMMANDER_WORKER_ID"] != "w-fixture" || !slices.Contains(os.Args, "--strict-mcp-config") || !slices.Contains(os.Args, "/dev/fd/3") {
		os.Exit(4)
	}
	input, err := io.ReadAll(os.Stdin)
	if err != nil {
		os.Exit(5)
	}
	if slices.Contains(os.Args, "--input-format") {
		if !slices.Contains(os.Args, "--resume") || !strings.Contains(string(input), `"subtype":"initialize"`) {
			os.Exit(6)
		}
		_, _ = io.WriteString(os.Stdout, `{"type":"control_response","session_id":"session-fixture","response":{"subtype":"success","request_id":"commander-native-resume"}}`+"\n")
	} else {
		if (!slices.Contains(os.Args, "--session-id") && !slices.Contains(os.Args, "--resume")) || string(input) != "follow-up" {
			os.Exit(7)
		}
		_, _ = io.WriteString(os.Stdout, `{"type":"system","subtype":"init","session_id":"session-fixture"}`+"\n"+`{"type":"result","subtype":"success","session_id":"session-fixture","result":"done"}`+"\n")
	}
	os.Exit(0)
}

func TestAnonymousMCPConfigManagedTurnsAndResume(t *testing.T) {
	t.Setenv("COMMANDER_TEST_CONFIG_PIPE", "legacy")
	t.Setenv("COMMANDER_TEST_AGENT_BINARY", os.Args[0])
	dir := t.TempDir()
	executable := filepath.Join(dir, "claude-fixture")
	script := "#!/bin/sh\nexec \"$COMMANDER_TEST_AGENT_BINARY\" -test.run='^TestMCPConfigPipeHelper$' -- \"$@\"\n"
	if err := os.WriteFile(executable, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	j := job{Claude: executable, Executable: "/fixture/agentctl", Socket: "/fixture/socket", Worker: service.LaunchSpec{ID: "w-fixture", RunID: "r-fixture", Role: "worker", Path: dir}}
	if err := initializeLegacyResume(t.Context(), j, dir, "session-fixture"); err != nil {
		t.Fatalf("resume initialization: %v", err)
	}
	a := &api{localapi.New(filepath.Join(dir, "unavailable.sock"), "")}
	for _, resume := range []bool{false, true, true} {
		if resume {
			j.Worker.Reattach = &service.ReattachSpec{}
		}
		state, err := runManagedTurn(t.Context(), j, dir, a, &screen{}, "/v1/workers/w-fixture", "session-fixture", "follow-up", resume)
		if err != nil || state != "completed" {
			t.Fatalf("managed turn resume=%v: %s (%v)", resume, state, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "mcp.json")); !os.IsNotExist(err) {
		t.Fatalf("MCP configuration remained on disk: %v", err)
	}
}

func TestAnonymousMCPConfigMalformedStreamClosesPipe(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	process, err := newAgentProcess(ctx, "/bin/sh", bytes.Repeat([]byte("a"), maxMCPConfigBytes), "-c", "printf 'invalid-json\\n'; exec sleep 10")
	if err != nil {
		t.Fatal(err)
	}
	defer process.Close()
	if err := runClaude(process, &screen{}); err == nil {
		t.Fatal("accepted malformed stream")
	}
	if _, err := process.reader.Stat(); !errors.Is(err, os.ErrClosed) {
		t.Fatal("read descriptor remains open")
	}
	if _, err := process.writer.Stat(); !errors.Is(err, os.ErrClosed) {
		t.Fatal("write descriptor remains open")
	}
}

func waitForFixtureFile(t *testing.T, path string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		if _, err := os.Stat(path); err == nil {
			return
		} else if !os.IsNotExist(err) {
			t.Fatal(err)
		}
		if time.Now().After(deadline) {
			t.Fatal("descendant fixture did not reach the expected state")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestClaudeOutputWithInheritedDescriptors(t *testing.T) {
	for _, cancelEarly := range []bool{true, false} {
		name := "bounded post-exit drain"
		if cancelEarly {
			name = "cancellation"
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			ready, release, finished := filepath.Join(dir, "ready"), filepath.Join(dir, "release"), filepath.Join(dir, "finished")
			t.Cleanup(func() {
				if err := os.WriteFile(release, nil, 0600); err != nil {
					t.Error(err)
					return
				}
				waitForFixtureFile(t, finished)
			})
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			script := `( : > "$1"; while [ ! -e "$2" ]; do sleep 0.02; done; : > "$3" ) & exit 0`
			process, err := newAgentProcess(ctx, "/bin/sh", bytes.Repeat([]byte("a"), maxMCPConfigBytes), "-c", script, "fixture", ready, release, finished)
			if err != nil {
				t.Fatal(err)
			}
			defer process.Close()
			done := make(chan error, 1)
			go func() { done <- runClaude(process, &screen{}) }()
			waitForFixtureFile(t, ready)
			if cancelEarly {
				cancel()
			}
			select {
			case err := <-done:
				if cancelEarly && !errors.Is(err, context.Canceled) {
					t.Fatalf("cancelled runner returned %v", err)
				}
				if !cancelEarly && (err == nil || !strings.Contains(err.Error(), "output may be incomplete")) {
					t.Fatalf("unclosed output returned %v", err)
				}
			case <-time.After(3 * time.Second):
				cancel()
				t.Fatal("runner remained blocked on inherited output")
			}
		})
	}
}

func TestLegacyResumeCancellationClosesInheritedOutput(t *testing.T) {
	dir := t.TempDir()
	ready, release, finished := filepath.Join(dir, "ready"), filepath.Join(dir, "release"), filepath.Join(dir, "finished")
	t.Setenv("COMMANDER_TEST_LINGER_READY", ready)
	t.Setenv("COMMANDER_TEST_LINGER_RELEASE", release)
	t.Setenv("COMMANDER_TEST_LINGER_FINISHED", finished)
	t.Cleanup(func() {
		if err := os.WriteFile(release, nil, 0600); err != nil {
			t.Error(err)
			return
		}
		waitForFixtureFile(t, finished)
	})
	executable := filepath.Join(dir, "resume-fixture")
	script := "#!/bin/sh\ncat /dev/fd/3 >/dev/null\ncat >/dev/null\nprintf '%s\\n' '{\"type\":\"control_response\",\"session_id\":\"session-fixture\",\"response\":{\"subtype\":\"success\",\"request_id\":\"commander-native-resume\"}}'\n( : > \"$COMMANDER_TEST_LINGER_READY\"; while [ ! -e \"$COMMANDER_TEST_LINGER_RELEASE\" ]; do sleep 0.02; done; : > \"$COMMANDER_TEST_LINGER_FINISHED\" ) & exit 0\n"
	if err := os.WriteFile(executable, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	j := job{Claude: executable, Worker: service.LaunchSpec{ID: "w-fixture", RunID: "r-fixture", Role: "worker", Path: dir}}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- initializeLegacyResume(ctx, j, dir, "session-fixture") }()
	waitForFixtureFile(t, ready)
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("cancelled resume succeeded")
		}
	case <-time.After(time.Second):
		t.Fatal("resume remained blocked on inherited output")
	}
}

func readAgentConfigFromChild(t *testing.T, process *agentProcess) []byte {
	t.Helper()
	path, args := process.Path, process.Args
	defer func() { process.Path, process.Args = path, args }()
	process.Path = os.Args[0]
	process.Args = []string{os.Args[0], "-test.run=^TestMCPConfigPipeHelper$"}
	process.Env = append(os.Environ(), "COMMANDER_TEST_CONFIG_PIPE=capture")
	var output bytes.Buffer
	process.Stdout = &output
	if err := process.Start(); err != nil {
		t.Fatal(err)
	}
	if err := process.Wait(); err != nil {
		t.Fatal(err)
	}
	return output.Bytes()
}

func TestAnonymousMCPConfigLargeAndRepeated(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("anonymous descriptor path is unsupported")
	}
	for range 5 {
		data := bytes.Repeat([]byte("a"), 512<<10)
		process, err := newAgentProcess(t.Context(), os.Args[0], data, "-test.run=^TestMCPConfigPipeHelper$")
		if err != nil {
			t.Fatal(err)
		}
		process.Env = append(os.Environ(), "COMMANDER_TEST_CONFIG_PIPE=capture")
		var output bytes.Buffer
		process.Stdout = &output
		if err := process.Start(); err != nil {
			t.Fatal(err)
		}
		if err := process.Wait(); err != nil || !bytes.Equal(output.Bytes(), data) {
			t.Fatalf("large descriptor delivery failed: %v", err)
		}
		if err := process.Close(); err != nil {
			t.Fatal(err)
		}
		if _, err := process.reader.Stat(); !errors.Is(err, os.ErrClosed) {
			t.Fatal("read descriptor remains open")
		}
		if _, err := process.writer.Stat(); !errors.Is(err, os.ErrClosed) {
			t.Fatal("write descriptor remains open")
		}
	}
}

func TestAnonymousMCPConfigStartFailureClosesResources(t *testing.T) {
	process, err := newAgentProcess(t.Context(), filepath.Join(t.TempDir(), "missing"), []byte("{}"))
	if err != nil {
		t.Fatal(err)
	}
	if err := process.Start(); err == nil {
		t.Fatal("missing executable started")
	}
	_ = process.Close()
	if _, err := process.reader.Stat(); !errors.Is(err, os.ErrClosed) {
		t.Fatal("read descriptor remains open")
	}
	if _, err := process.writer.Stat(); !errors.Is(err, os.ErrClosed) {
		t.Fatal("write descriptor remains open")
	}
}

func TestAnonymousMCPConfigIncompleteDeliveryDoesNotHang(t *testing.T) {
	for _, tc := range []struct {
		name, command string
		cancel        bool
	}{
		{"early exit", "exit 0", false},
		{"descendant retains reader", "sleep 3 >/dev/null 2>&1 & exit 0", false},
		{"cancel no reader", "exec sleep 10", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			process, err := newAgentProcess(ctx, "/bin/sh", bytes.Repeat([]byte("a"), maxMCPConfigBytes), "-c", tc.command)
			if err != nil {
				t.Fatal(err)
			}
			defer process.Close()
			if err := process.Start(); err != nil {
				t.Fatal(err)
			}
			if tc.cancel {
				cancel()
			}
			done := make(chan error, 1)
			go func() { done <- process.Wait() }()
			select {
			case err := <-done:
				if err == nil {
					t.Fatal("incomplete configuration delivery succeeded")
				}
			case <-time.After(2 * time.Second):
				cancel()
				_ = process.Cmd.Process.Kill()
				_ = process.Close()
				t.Fatal("configuration writer did not stop")
			}
		})
	}
}

func TestAnonymousMCPConfigBounds(t *testing.T) {
	if _, err := newAgentProcess(t.Context(), "/bin/true", bytes.Repeat([]byte("a"), maxMCPConfigBytes+1)); err == nil {
		t.Fatal("accepted oversized configuration")
	}
	if _, err := newAgentProcess(t.Context(), "/bin/true", nil); err == nil {
		t.Fatal("accepted empty configuration")
	}
}
