package harness

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func writeProbeExecutable(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), mode); err != nil {
		t.Fatal(err)
	}
}

func testCodexProfile(t *testing.T, f *fixture) string {
	t.Helper()
	profile := filepath.Join(f.home, "dedicated-profile")
	if err := os.Mkdir(profile, 0700); err != nil {
		t.Fatal(err)
	}
	f.vars["AGENT_COMMANDER_CODEX_PROFILE"] = profile
	return profile
}

func TestManagedProbeUsesExplicitNativeExecutable(t *testing.T) {
	for _, id := range []string{"claude", "codex"} {
		t.Run(id, func(t *testing.T) {
			f := newFixture(t)
			f.install(t, id)
			catalog := entry(t, id)
			executable := filepath.Join(f.home, "alternate", id)
			writeProbeExecutable(t, executable, 0700)
			f.vars[nativeOverride[id]] = executable
			pinned := filepath.Join(f.home, "harnesses")
			f.vars["AGENT_ACP_HARNESS_DIR"] = pinned
			writeProbeExecutable(t, filepath.Join(pinned, "node_modules", ".bin", id), 0700)
			profile := ""
			canonicalProfile := ""
			if id == "codex" {
				profile = testCodexProfile(t, f)
				var err error
				canonicalProfile, err = filepath.EvalSymlinks(profile)
				if err != nil {
					t.Fatal(err)
				}
			}
			var calls [][]string
			f.env.Run = func(_ context.Context, dir string, env []string, argv ...string) ([]byte, int, error) {
				calls = append(calls, argv)
				expectedProfile := profile
				if profile != "" && slices.Equal(argv[1:], catalog.Status.Args) {
					expectedProfile = canonicalProfile
				}
				if expectedProfile != "" && (dir != expectedProfile || !slices.Contains(env, "CODEX_HOME="+expectedProfile)) {
					t.Errorf("probe did not use the dedicated profile: dir=%q", dir)
				}
				if slices.Equal(argv[1:], catalog.VersionArgs) {
					return []byte("9.8.7"), 0, nil
				}
				if id == "claude" {
					return []byte(`{"loggedIn":true}`), 0, nil
				}
				return []byte("Test login"), 0, nil
			}
			status := Check(context.Background(), f.env, catalog, Settings{})
			if !status.Installed || status.Executable != executable || status.Version != "9.8.7" ||
				status.Auth.State != SignedIn || !status.Login.Available {
				t.Fatalf("status = %+v", status)
			}
			if len(calls) != 2 || !slices.Equal(calls[0], append([]string{executable}, catalog.VersionArgs...)) ||
				!slices.Equal(calls[1], append([]string{executable}, catalog.Status.Args...)) {
				t.Fatalf("version and login-status arguments = %v", calls)
			}
		})
	}
}

func TestManagedCodexAuthDoesNotRunWhenProfileDisappears(t *testing.T) {
	f := newFixture(t)
	f.install(t, "codex")
	profile := testCodexProfile(t, f)
	catalog := entry(t, "codex")
	f.env.Run = func(_ context.Context, _ string, _ []string, argv ...string) ([]byte, int, error) {
		if !slices.Equal(argv[1:], catalog.VersionArgs) {
			t.Errorf("unexpected probe after the managed profile disappeared: %v", argv)
			return nil, 1, nil
		}
		if err := os.Remove(profile); err != nil {
			t.Fatal(err)
		}
		return []byte("codex 1.2.3"), 0, nil
	}
	status := Check(t.Context(), f.env, catalog, Settings{})
	if status.Auth.State != Unknown {
		t.Fatalf("auth state after profile removal: %+v", status.Auth)
	}
}

func TestManagedProbeUsesOnlyPinnedDirectoryForCodexByDefault(t *testing.T) {
	f := newFixture(t)
	f.install(t, "codex")
	f.install(t, "claude")
	pinned := filepath.Join(f.home, "harnesses")
	f.vars["AGENT_ACP_HARNESS_DIR"] = pinned
	codex := filepath.Join(pinned, "node_modules", ".bin", "codex")
	writeProbeExecutable(t, codex, 0700)
	check := func(id string) Status { return Check(context.Background(), f.env, entry(t, id), Settings{}) }
	if got := check("codex").Executable; got != codex {
		t.Fatalf("pinned Codex = %q, want %q", got, codex)
	}
	if got := check("claude").Executable; got != filepath.Join(f.bin, "claude") {
		t.Fatalf("the adapter directory also changed the Claude CLI: %q", got)
	}
	if err := os.Remove(codex); err != nil {
		t.Fatal(err)
	}
	if status := check("codex"); status.Installed || status.Executable != "" {
		t.Fatalf("missing Codex fell back to PATH: %+v", status)
	}
	f.vars["AGENT_ACP_HARNESS_DIR"] = "relative-harness-root"
	if status := check("codex"); status.Installed || status.Executable != "" {
		t.Fatalf("relative harness directory fell back to PATH: %+v", status)
	}
}

func TestManagedProbeRejectsInvalidNativeAndAdapterOverrides(t *testing.T) {
	for _, id := range []string{"claude", "codex"} {
		t.Run(id, func(t *testing.T) {
			f := newFixture(t)
			catalog := entry(t, id)
			f.install(t, id)
			f.install(t, catalog.ACPAdapter)
			if id == "codex" {
				testCodexProfile(t, f)
			}
			pinned := filepath.Join(f.home, "harnesses")
			f.vars["AGENT_ACP_HARNESS_DIR"] = pinned
			writeProbeExecutable(t, filepath.Join(pinned, "node_modules", ".bin", id), 0700)
			writeProbeExecutable(t, filepath.Join(pinned, "node_modules", ".bin", catalog.ACPAdapter), 0700)
			nonExecutable := filepath.Join(f.home, "not-executable")
			writeProbeExecutable(t, nonExecutable, 0600)
			for _, path := range []string{"relative", filepath.Join(f.home, "missing"), nonExecutable, f.home} {
				f.vars[nativeOverride[id]] = path
				f.vars[acpOverride[catalog.ACPAdapter]] = path
				status := Check(context.Background(), f.env, catalog, Settings{})
				if status.Installed || status.Executable != "" || status.Auth.State != NotInstalled ||
					status.ACP.Installed || status.ACP.Mode != "adapter_missing" || status.Login.Available {
					t.Fatalf("invalid configuration %q fell back: %+v", path, status)
				}
			}
			if f.callCount() != 0 {
				t.Fatalf("invalid executable ran %d commands", f.callCount())
			}
			adapter := filepath.Join(f.home, "alternate", catalog.ACPAdapter)
			writeProbeExecutable(t, adapter, 0700)
			f.vars[acpOverride[catalog.ACPAdapter]] = adapter
			if got := f.env.adapterPath(catalog.ACPAdapter); got != adapter {
				t.Fatalf("ACP override = %q, want %q", got, adapter)
			}
			delete(f.vars, acpOverride[catalog.ACPAdapter])
			delete(f.vars, nativeOverride[id])
			pinnedAdapter := filepath.Join(pinned, "node_modules", ".bin", catalog.ACPAdapter)
			if got := f.env.adapterPath(catalog.ACPAdapter); got != pinnedAdapter {
				t.Fatalf("pinned ACP adapter = %q, want %q", got, pinnedAdapter)
			}
			if err := os.Remove(pinnedAdapter); err != nil {
				t.Fatal(err)
			}
			if status := Check(context.Background(), f.env, catalog, Settings{}); !status.Installed ||
				status.ACP.Installed || status.ACP.Mode != "adapter_missing" {
				t.Fatalf("missing pinned adapter fell back or hid the native install: %+v", status)
			}
			f.vars["AGENT_ACP_HARNESS_DIR"] = "relative-harness-root"
			if got := f.env.adapterPath(catalog.ACPAdapter); got != "" {
				t.Fatalf("relative ACP harness directory fell back: %q", got)
			}
		})
	}
}

func TestManagedProbeWatchesConfiguredAndUnderlyingPaths(t *testing.T) {
	f := newFixture(t)
	actual, err := filepath.EvalSymlinks(f.home)
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(actual, "real-binary")
	linked := filepath.Join(f.home, "binary-link")
	if err := os.Symlink("real-binary", linked); err != nil {
		t.Fatal(err)
	}
	f.vars["AGENT_COMMANDER_CODEX"] = linked
	f.vars["AGENT_COMMANDER_CODEX_ACP"] = filepath.Join(f.home, "missing-adapter")
	profileTarget := filepath.Join(actual, "real-profile")
	if err := os.Mkdir(profileTarget, 0700); err != nil {
		t.Fatal(err)
	}
	profile := filepath.Join(f.home, "linked-profile")
	if err := os.Symlink(profileTarget, profile); err != nil {
		t.Fatal(err)
	}
	f.vars["AGENT_COMMANDER_CODEX_PROFILE"] = profile
	paths := f.env.WatchPaths(entry(t, "codex"))
	for _, want := range []string{linked, target, f.vars["AGENT_COMMANDER_CODEX_ACP"], profile, profileTarget,
		filepath.Join(profile, "auth.json"), filepath.Join(profileTarget, "auth.json")} {
		if !slices.Contains(paths, want) {
			t.Errorf("watch paths %q do not contain %q", paths, want)
		}
	}
	delete(f.vars, "AGENT_COMMANDER_CODEX")
	delete(f.vars, "AGENT_COMMANDER_CODEX_ACP")
	pinned := filepath.Join(f.home, "not-yet-installed")
	f.vars["AGENT_ACP_HARNESS_DIR"] = pinned
	missingProfile := filepath.Join(f.home, "missing-profile")
	f.vars["AGENT_COMMANDER_CODEX_PROFILE"] = missingProfile
	paths = f.env.WatchPaths(entry(t, "codex"))
	for _, want := range []string{filepath.Join(pinned, "node_modules", ".bin", "codex"),
		filepath.Join(pinned, "node_modules", ".bin", "codex-acp"), missingProfile} {
		if !slices.Contains(paths, want) {
			t.Errorf("watch paths %q do not contain missing path %q", paths, want)
		}
	}
}

func TestManagedLoginUsesProbedExecutable(t *testing.T) {
	for _, valid := range []bool{true, false} {
		t.Run(fmt.Sprintf("valid=%t", valid), func(t *testing.T) {
			f := newFixture(t)
			f.install(t, "codex")
			profile := testCodexProfile(t, f)
			executable := filepath.Join(f.home, "alternate", "codex")
			if valid {
				writeProbeExecutable(t, executable, 0700)
			}
			f.vars["AGENT_COMMANDER_CODEX"] = executable
			log := filepath.Join(f.home, "tmux-argv")
			fakeTmux := filepath.Join(f.bin, "fake-tmux")
			script := fmt.Sprintf(`#!/bin/sh
case " $* " in
  *" has-session "*) exit 1 ;;
  *" new-session "*) printf '%%s\n' "$@" > %q ;;
  *" display-message "*) printf '%%s\n' '123 1000 $1 /tmp/ac-probe-fixture.sock' ;;
esac
`, log)
			if err := os.WriteFile(fakeTmux, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			f.vars["AGENT_COMMANDER_TMUX"] = fakeTmux
			f.install(t, "gemini")
			unrelated := make(chan struct{}, 1)
			originalRun := f.env.Run
			f.env.Run = func(ctx context.Context, dir string, env []string, argv ...string) ([]byte, int, error) {
				if filepath.Base(argv[0]) == "gemini" {
					wakeMonitor(unrelated)
					<-ctx.Done()
					return nil, -1, ctx.Err()
				}
				return originalRun(ctx, dir, env, argv...)
			}
			m, err := newMonitor(t.TempDir(), f.env, []Entry{entry(t, "codex"), entry(t, "gemini")})
			if err != nil {
				t.Fatal(err)
			}
			defer m.Close()
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			_, err = m.Login(ctx, "codex")
			select {
			case <-unrelated:
				t.Fatal("the sign-in request started an unrelated harness probe")
			default:
			}
			if !valid {
				if !errors.Is(err, ErrNoCommand) {
					t.Fatalf("invalid override opened a login session: %v", err)
				}
				if _, err := os.Stat(log); !os.IsNotExist(err) {
					t.Fatalf("invalid override reached tmux new-session: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			raw, err := os.ReadFile(log)
			if err != nil {
				t.Fatal(err)
			}
			args := strings.Split(strings.TrimRight(string(raw), "\n"), "\n")
			canonical, err := filepath.EvalSymlinks(profile)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(args[len(args)-2:], []string{executable, "login"}) ||
				!slices.Contains(args, "CODEX_HOME="+canonical) {
				t.Fatalf("login did not use the resolved executable and dedicated profile: %q", args)
			}
		})
	}
}

func TestClaudeStatusRequiresExplicitSignInEvidence(t *testing.T) {
	f := newFixture(t)
	f.install(t, "claude")
	e := entry(t, "claude")
	for _, test := range []struct {
		name, output, want string
		exit               int
	}{
		{name: "explicit signed in", output: `{"loggedIn":true}`, want: SignedIn},
		{name: "explicit signed out", output: `{"loggedIn":false}`, exit: 1, want: SignedOut},
		{name: "incomplete object", output: `{"error":"private provider detail"}`, exit: 1, want: Unknown},
		{name: "null state", output: `{"loggedIn":null}`, want: Unknown},
		{name: "string state", output: `{"loggedIn":"false"}`, want: Unknown},
		{name: "unreadable output", output: `temporary error`, exit: 2, want: Unknown},
	} {
		t.Run(test.name, func(t *testing.T) {
			f.outputs["claude auth status --json"] = test.output
			f.codes["claude auth status --json"] = test.exit
			got := Check(t.Context(), f.env, e, Settings{}).Auth
			if got.State != test.want || got.Source != "status_command" || strings.Contains(got.Detail, "private provider detail") {
				t.Fatalf("auth = %+v, want %s without raw provider output", got, test.want)
			}
		})
	}
}

func TestCodexStatusDistinguishesSignedOutFromProbeFailure(t *testing.T) {
	f := newFixture(t)
	f.install(t, "codex")
	testCodexProfile(t, f)
	e := entry(t, "codex")
	for _, test := range []struct {
		name, output, want string
		exit               int
	}{
		{name: "explicit signed out", output: "Not logged in\n", exit: 1, want: SignedOut},
		{name: "warning then signed out", output: "warning\nNot logged in\n", exit: 1, want: SignedOut},
		{name: "configuration error", output: "Error loading configuration: private provider detail\n", exit: 1, want: Unknown},
		{name: "partial marker in error", output: "Error following 'Not logged in' status\n", exit: 1, want: Unknown},
		{name: "missing output", exit: 1, want: Unknown},
		{name: "wrong exit", output: "Not logged in\n", exit: 2, want: Unknown},
	} {
		t.Run(test.name, func(t *testing.T) {
			f.outputs["codex login status"] = test.output
			f.codes["codex login status"] = test.exit
			got := Check(t.Context(), f.env, e, Settings{}).Auth
			if got.State != test.want || got.Source != "status_command" || strings.Contains(got.Detail, "private provider detail") {
				t.Fatalf("auth = %+v, want %s without raw provider output", got, test.want)
			}
		})
	}
}
