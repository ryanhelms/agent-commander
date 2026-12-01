package harness

import (
	"context"
	"os/exec"
	"testing"
	"time"
)

func TestLoginSessionReplacementReportsEachEnd(t *testing.T) {
	for _, test := range []struct {
		name          string
		restartServer bool
	}{
		{name: "same server"},
		{name: "restarted server", restartServer: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			ended := make(chan string, 3)
			s := newSessions(t.TempDir(), DefaultEnv(), func(id string) { ended <- id })
			tmux, err := s.tmux()
			if err != nil {
				t.Skip("tmux is not installed")
			}
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			t.Cleanup(func() { _ = exec.Command(tmux, "-N", "-L", s.label, "kill-server").Run() })
			run := func(args ...string) {
				t.Helper()
				out, err := exec.CommandContext(ctx, tmux, append([]string{"-L", s.label, "-f", "/dev/null"}, args...)...).CombinedOutput()
				if err != nil {
					t.Fatalf("tmux %v: %v: %s", args, err, out)
				}
			}
			expectEnd := func() {
				t.Helper()
				select {
				case id := <-ended:
					if id != "fixture" {
						t.Fatalf("ended %s, want fixture", id)
					}
				case <-ctx.Done():
					t.Fatal("session end was not reported")
				}
			}
			e := Entry{ID: "fixture", Name: "Fixture"}
			first, err := s.open(ctx, e, "login", []string{"/bin/echo"})
			if err != nil {
				t.Fatal(err)
			}
			if test.restartServer {
				run("kill-server")
				run("new-session", "-d", "-s", "login-fixture", "sleep", "20")
			} else {
				run("new-session", "-d", "-s", "fixture-keeper", "sleep", "20")
				run("kill-session", "-t", "=login-fixture", ";", "new-session", "-d", "-s", "login-fixture", "sleep", "20")
			}
			replacement, err := s.open(ctx, e, "login", []string{"/bin/echo"})
			if err != nil {
				t.Fatal(err)
			}
			if sameID := replacement.SessionID == first.SessionID; sameID != test.restartServer {
				t.Fatalf("first = %+v, replacement = %+v, want reused ID: %t", first, replacement, test.restartServer)
			}

			// The first session must report its end while its replacement is still alive.
			expectEnd()
			again, err := s.open(ctx, e, "login", []string{"/bin/echo"})
			if err != nil || again != replacement {
				t.Fatalf("repeat open = %+v, %v; want replacement %+v", again, err, replacement)
			}
			run("kill-session", "-t", "=login-fixture")
			expectEnd()
			select {
			case id := <-ended:
				t.Fatalf("extra session end: %s", id)
			default:
			}
		})
	}
}
