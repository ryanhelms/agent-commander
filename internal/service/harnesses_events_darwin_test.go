//go:build darwin && cgo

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

	"agentcommander/internal/harness"
)

func TestHarnessSSEReportsNativeCredentialFileChanges(t *testing.T) {
	home := t.TempDir()
	binDir := filepath.Join(home, "bin")
	credentialDir := filepath.Join(home, ".claude")
	for _, directory := range []string{binDir, credentialDir} {
		if err := os.Mkdir(directory, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	claude := filepath.Join(binDir, "claude-fixture")
	adapter := filepath.Join(binDir, "claude-acp-fixture")
	for _, path := range []string{claude, adapter} {
		if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 1\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	credential := filepath.Join(credentialDir, ".credentials.json")
	values := map[string]string{
		"PATH":                       binDir,
		"AGENT_COMMANDER_CLAUDE":     claude,
		"AGENT_COMMANDER_CLAUDE_ACP": adapter,
	}
	env := harness.Env{
		Home: home, Getenv: func(key string) string { return values[key] },
		Now: time.Now, Timeout: time.Second,
		Run: func(_ context.Context, _ string, _ []string, argv ...string) ([]byte, int, error) {
			switch {
			case slices.Equal(argv, []string{claude, "--version"}):
				return []byte("2.1.0 (fixture)"), 0, nil
			case slices.Equal(argv, []string{claude, "auth", "status", "--json"}):
				if _, err := os.Stat(credential); err == nil {
					return []byte(`{"loggedIn":true,"email":"fixture@example.test","subscriptionType":"fixture-plan"}`), 0, nil
				}
				return []byte(`{"loggedIn":false}`), 0, nil
			case len(argv) > 0 && argv[0] == "/usr/bin/security":
				return nil, 1, nil
			default:
				return nil, 1, nil
			}
		},
	}
	monitor, err := harness.NewMonitor(t.TempDir(), env)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(monitor.Close)

	routes := &harnessRoutes{}
	routes.once.Do(func() { routes.monitor = monitor })
	mux := newRouteMux()
	routes.register(mux)
	server := httptest.NewServer(mux)
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 9*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/v1/harnesses/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err := server.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK || response.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("harness stream: %s (%s)", response.Status, response.Header.Get("Content-Type"))
	}
	stream := bufio.NewScanner(response.Body)
	next := func(want string) harness.Status {
		t.Helper()
		for stream.Scan() {
			payload, found := strings.CutPrefix(stream.Text(), "data: ")
			if !found {
				continue
			}
			var frame harnessList
			if err := json.Unmarshal([]byte(payload), &frame); err != nil {
				t.Fatal(err)
			}
			for _, item := range frame.Harnesses {
				if item.ID == "claude" && item.Auth.State == want {
					return item
				}
			}
		}
		t.Fatalf("stream ended before %s: %v", want, stream.Err())
		return harness.Status{}
	}

	first := next(harness.SignedOut)
	if !first.Installed || first.Executable != claude || first.Version != "2.1.0" || !first.ACP.Installed {
		t.Fatalf("unexpected status from owner stream: %+v", first)
	}
	replacement := filepath.Join(credentialDir, "replace")
	if err := os.WriteFile(replacement, []byte("synthetic sign-in"), 0o600); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if err := os.Rename(replacement, credential); err != nil {
		t.Fatal(err)
	}
	signedIn := next(harness.SignedIn)
	t.Logf("credential file creation to signed-in frame: %s", time.Since(start))
	if signedIn.Auth.Account != "fixture@example.test" || signedIn.Auth.Plan != "fixture-plan" || signedIn.Changed != "auth" {
		t.Fatalf("unexpected signed-in frame: %+v", signedIn.Auth)
	}
	start = time.Now()
	if err := os.Remove(credential); err != nil {
		t.Fatal(err)
	}
	signedOut := next(harness.SignedOut)
	t.Logf("credential file removal to signed-out frame: %s", time.Since(start))
	if signedOut.Changed != "auth" {
		t.Fatalf("unexpected changed field: %q", signedOut.Changed)
	}
}
