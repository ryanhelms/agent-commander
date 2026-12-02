package harness

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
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
			first, err := s.open(ctx, e, "login", []string{"/bin/echo"}, codexProfile{})
			if err != nil {
				t.Fatal(err)
			}
			if test.restartServer {
				run("kill-server")
				// The kill client may exit before the old server stops listening.
				// Wait for that independently of the session-end callback.
				waitForTmuxListenerExit(t, ctx, first.SocketPath)
				run("new-session", "-d", "-s", "login-fixture", "sleep", "20")
			} else {
				run("new-session", "-d", "-s", "fixture-keeper", "sleep", "20")
				run("kill-session", "-t", "=login-fixture", ";", "new-session", "-d", "-s", "login-fixture", "sleep", "20")
			}
			replacement, err := s.open(ctx, e, "login", []string{"/bin/echo"}, codexProfile{})
			if err != nil {
				t.Fatal(err)
			}
			if sameID := replacement.SessionID == first.SessionID; sameID != test.restartServer {
				t.Fatalf("first = %+v, replacement = %+v, want reused ID: %t", first, replacement, test.restartServer)
			}
			if replacement.SocketPath != first.SocketPath {
				t.Fatalf("replacement socket = %q, want %q", replacement.SocketPath, first.SocketPath)
			}

			// The first session must report its end while its replacement is still alive.
			expectEnd()
			again, err := s.open(ctx, e, "login", []string{"/bin/echo"}, codexProfile{})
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

func waitForTmuxListenerExit(t *testing.T, ctx context.Context, path string) {
	t.Helper()
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	var dialer net.Dialer
	for {
		conn, err := dialer.DialContext(ctx, "unix", path)
		// tmux can leave the socket file behind after closing its listener.
		if errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, os.ErrNotExist) {
			return
		}
		if err != nil {
			t.Fatalf("could not check the fixture tmux listener: %v", err)
		}
		_ = conn.Close()
		select {
		case <-ctx.Done():
			t.Fatalf("fixture tmux did not close its listener: %v", ctx.Err())
		case <-tick.C:
		}
	}
}

func TestManagedCodexLoginSessionsFollowThePhysicalProfile(t *testing.T) {
	tmux, err := exec.LookPath("tmux")
	if err != nil {
		t.Skip("tmux is not installed")
	}
	f := newFixture(t)
	profile := testCodexProfile(t, f)
	f.vars["AGENT_COMMANDER_TMUX"] = tmux
	f.codes["codex login status"] = 1
	f.outputs["codex login status"] = "Not logged in\n"
	script := "#!/bin/sh\nprintf '%s\\n' \"$CODEX_HOME\" > .fixture-login\n"
	if err := os.WriteFile(filepath.Join(f.bin, "codex"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	state := t.TempDir()
	newLoginMonitor := func() *Monitor {
		m, err := newMonitor(state, f.env, []Entry{entry(t, "codex")})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(m.Close)
		return m
	}
	m := newLoginMonitor()
	t.Cleanup(func() { _ = exec.Command(tmux, "-N", "-L", m.sessions.label, "kill-server").Run() })
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	login := func(m *Monitor) Attachment {
		t.Helper()
		attachment, err := m.Login(ctx, "codex")
		if err != nil {
			t.Fatal(err)
		}
		return attachment
	}
	waitForLogin := func() {
		t.Helper()
		want, err := filepath.EvalSymlinks(profile)
		if err != nil {
			t.Fatal(err)
		}
		for {
			raw, err := os.ReadFile(filepath.Join(profile, ".fixture-login"))
			if err == nil && len(raw) != 0 {
				if strings.TrimSpace(string(raw)) != want {
					t.Fatalf("login CODEX_HOME = %q, want %q", raw, want)
				}
				return
			}
			select {
			case <-ctx.Done():
				t.Fatal("tmux did not run the fixture login in the selected profile")
			case <-time.After(10 * time.Millisecond):
			}
		}
	}
	first := login(m)
	waitForLogin()
	if again := login(m); again != first {
		t.Fatalf("same profile got two sessions: %+v and %+v", first, again)
	}
	if err := os.Rename(profile, profile+"-previous"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(profile, 0700); err != nil {
		t.Fatal(err)
	}
	second := login(m)
	if second == first {
		t.Fatal("a replaced profile adopted the old login session")
	}
	waitForLogin()
	m.Close()
	if afterRestart := login(newLoginMonitor()); afterRestart != second {
		t.Fatalf("reopened monitor did not adopt the current profile's login: %+v", afterRestart)
	}
}

func TestManagedCodexLoginDoesNotStartAfterProfileDisappears(t *testing.T) {
	f := newFixture(t)
	profile := testCodexProfile(t, f)
	f.install(t, "codex")
	dispatched := filepath.Join(f.home, "dispatched")
	fakeTmux := filepath.Join(f.bin, "fake-tmux")
	script := fmt.Sprintf(`#!/bin/sh
case " $* " in
  *" has-session "*) /bin/rmdir %q; exit 1 ;;
  *" new-session "*) : > %q ;;
  *" display-message "*) printf '%%s\n' '123 1000 $1 /tmp/ac-probe-fixture.sock' ;;
esac
`, profile, dispatched)
	if err := os.WriteFile(fakeTmux, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	f.vars["AGENT_COMMANDER_TMUX"] = fakeTmux
	m, err := newMonitor(t.TempDir(), f.env, []Entry{entry(t, "codex")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	if _, err := m.Login(t.Context(), "codex"); err == nil {
		t.Error("login accepted a profile that disappeared before dispatch")
	}
	if _, err := os.Stat(dispatched); !os.IsNotExist(err) {
		t.Fatalf("native login was dispatched after profile removal: %v", err)
	}
}

func TestManagedCodexLoginChildRejectsAnUnboundDirectory(t *testing.T) {
	for _, kind := range []string{"fallback cwd", "profile replaced", "permissions changed", "profile environment changed"} {
		t.Run(kind, func(t *testing.T) {
			f := newFixture(t)
			path := testCodexProfile(t, f)
			profile := observeCodexProfile(f.env, entry(t, "codex"))
			if profile.info == nil {
				t.Fatal("could not observe the fixture profile")
			}
			cwd, codeHome := profile.path, profile.path
			switch kind {
			case "fallback cwd":
				cwd = f.home
			case "profile replaced":
				if err := os.Rename(path, path+"-previous"); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(path, 0700); err != nil {
					t.Fatal(err)
				}
			case "permissions changed":
				if err := os.Chmod(path, 0755); err != nil {
					t.Fatal(err)
				}
			case "profile environment changed":
				codeHome = f.home
			}

			marker := filepath.Join(f.home, "login-invoked")
			args := append(profile.loginCommand(), "/usr/bin/touch", marker)
			cmd := exec.CommandContext(t.Context(), args[0], args[1:]...)
			cmd.Dir = cwd
			cmd.Env = []string{"CODEX_HOME=" + codeHome, "matches=yes"}
			out, err := cmd.CombinedOutput()
			if err == nil || !strings.Contains(string(out), "profile changed before sign-in") {
				t.Fatalf("managed login guard returned %q, %v", out, err)
			}
			if _, err := os.Stat(marker); !os.IsNotExist(err) {
				t.Fatalf("the child ran the login command: %v", err)
			}
		})
	}
}
