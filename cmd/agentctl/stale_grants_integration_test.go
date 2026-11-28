package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentcommander/internal/localapi"
	"agentcommander/internal/plugins"
	"agentcommander/internal/service"
)

func TestServiceStartsAcrossUnavailableScopedGrant(t *testing.T) {
	if os.Getenv("AGENT_COMMANDER_TEST_INTEGRATION") != "1" {
		t.Skip("requires an agentctl build and disposable Unix sockets")
	}
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("the example plugin needs node on PATH")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	state, err := os.MkdirTemp("/tmp", "ac-stale-grant-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(state) })
	socket := filepath.Join(state, "s.sock")
	t.Setenv("AGENT_COMMANDER_HOME", state)
	t.Setenv("AGENT_COMMANDER_SOCKET", socket)
	t.Setenv("AGENT_COMMANDER_HOSTED_CONFIG", "")
	t.Setenv("AGENT_COMMANDER_ACP_BROKER", "")
	t.Setenv("AGENT_COMMANDER_TOKEN", "")

	binary := filepath.Join(state, "agentctl")
	if out, err := exec.CommandContext(ctx, "go", "build", "-o", binary, ".").CombinedOutput(); err != nil {
		t.Fatalf("build agentctl: %v\n%s", err, out)
	}
	exampleDir := t.TempDir()
	if err := os.CopyFS(exampleDir, os.DirFS("../../examples/plugins/hello")); err != nil {
		t.Fatal(err)
	}
	manifestPath := filepath.Join(exampleDir, "plugin.json")
	manifest, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifestPath, bytes.ReplaceAll(manifest, []byte("example.hello"), []byte("adag.mqtt")), 0600); err != nil {
		t.Fatal(err)
	}
	record, err := plugins.Install(ctx, state, exampleDir, plugins.InstallOptions{Reserved: compiledToolIDs()})
	if err != nil {
		t.Fatal(err)
	}

	project, other := t.TempDir(), t.TempDir()
	const tool = "adag.mqtt.echo"
	for _, path := range []string{project, other} {
		if err := plugins.Grant(state, tool, 1, path, nil); err != nil {
			t.Fatal(err)
		}
	}
	grantsPath := filepath.Join(state, "tool-grants.json")
	original, err := os.ReadFile(grantsPath)
	if err != nil {
		t.Fatal(err)
	}

	installedPath := filepath.Join(plugins.Root(state), "installed.json")
	installed, err := os.ReadFile(installedPath)
	if err != nil {
		t.Fatal(err)
	}
	older := record
	older.Tools = append([]plugins.ToolRecord(nil), older.Tools...)
	for i := range older.Tools {
		older.Tools[i].Version++
	}
	incompatible, err := json.Marshal(map[string]any{"schema": 1, "plugins": []plugins.Record{older}})
	if err != nil {
		t.Fatal(err)
	}
	for _, phase := range []struct {
		name   string
		config []byte
		loaded bool
	}{
		{name: "available", config: installed, loaded: true},
		{name: "unregistered", config: []byte(`{"schema":1,"plugins":[]}`)},
		{name: "other version", config: incompatible},
		{name: "available again", config: installed, loaded: true},
	} {
		t.Run(phase.name, func(t *testing.T) {
			if err := os.WriteFile(installedPath, phase.config, 0600); err != nil {
				t.Fatal(err)
			}
			serve := exec.CommandContext(ctx, binary, "serve")
			var log bytes.Buffer
			serve.Stderr = &log
			if err := serve.Start(); err != nil {
				t.Fatal(err)
			}
			stopped := false
			t.Cleanup(func() {
				if !stopped {
					serve.Process.Kill()
					serve.Wait()
				}
			})
			client := localapi.New(socket, "")
			ready, stop := context.WithTimeout(ctx, 10*time.Second)
			defer stop()
			for {
				if _, err := client.Do(ready, http.MethodGet, "/v1/health", nil); err == nil {
					break
				}
				select {
				case <-ready.Done():
					t.Fatal("service did not become ready")
				case <-time.After(20 * time.Millisecond):
				}
			}
			var snapshot service.PluginList
			raw, err := client.Do(ctx, http.MethodGet, "/v1/plugins", nil)
			if err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(raw, &snapshot); err != nil {
				t.Fatal(err)
			}
			active := map[string]bool{}
			for _, plugin := range snapshot.Plugins {
				for _, descriptor := range plugin.Tools {
					if descriptor.ID == tool {
						for _, grant := range descriptor.Grants {
							active[grant.Project] = grant.Active
						}
					}
				}
			}
			if active[project] != phase.loaded || active[other] != phase.loaded {
				t.Fatalf("expected active=%t for both grants, got %v", phase.loaded, active)
			}
			if out, err := exec.CommandContext(ctx, binary, "start").CombinedOutput(); err != nil {
				t.Fatalf("start with a ready service: %v\n%s", err, out)
			}
			if err := serve.Process.Signal(os.Interrupt); err != nil {
				t.Fatal(err)
			}
			err = serve.Wait()
			stopped = true
			if err != nil {
				t.Fatalf("stop fixture service: %v\n%s", err, log.String())
			}
			count := strings.Count(log.String(), `warning: scoped tool "`+tool+`" is unavailable`)
			if (phase.loaded && count != 0) || (!phase.loaded && count != 1) {
				t.Fatalf("unexpected warning count %d: %s", count, log.String())
			}
			got, err := os.ReadFile(grantsPath)
			if err != nil || !bytes.Equal(original, got) {
				t.Fatalf("the service changed the grant file: %v", err)
			}
		})
	}

	t.Run("fatal startup error", func(t *testing.T) {
		const privateMarker = "private malformed id"
		invalid, err := json.Marshal(map[string]any{"projects": []any{map[string]any{"path": project, "tools": map[string]int{privateMarker: 1}}}})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(grantsPath, invalid, 0600); err != nil {
			t.Fatal(err)
		}
		// Earlier start discarded the failed child's status and waited eight seconds.
		failureCtx, stop := context.WithTimeout(ctx, 5*time.Second)
		defer stop()
		out, err := exec.CommandContext(failureCtx, binary, "start").CombinedOutput()
		message := string(out)
		if err == nil || !strings.Contains(message, "exited before readiness while loading tool-grants.json") ||
			!strings.Contains(message, "exit status 78") || !strings.Contains(message, "service.log") ||
			strings.Contains(message, privateMarker) {
			t.Fatalf("unexpected start result: %v %q", err, message)
		}
		log, err := os.ReadFile(filepath.Join(state, "service.log"))
		if err != nil || !bytes.Contains(log, []byte(privateMarker)) {
			t.Fatalf("the private startup log lacks the cause: %v", err)
		}
	})
}
