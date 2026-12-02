package provider

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentcommander/internal/harness"
	"agentcommander/internal/service"
)

const credentialProfileFixtureEnv = "AGENT_COMMANDER_TEST_CREDENTIAL_PROFILE_WORKER"

func TestWorkerCredentialProfileFixture(t *testing.T) {
	label := os.Getenv(credentialProfileFixtureEnv)
	if label == "" {
		t.Skip("tmux runner fixture only")
	}
	launch := os.Args[len(os.Args)-1]
	workerID := filepath.Base(filepath.Dir(launch))
	j := job{
		Worker:  service.LaunchSpec{ID: workerID},
		Harness: "codex",
		Codex:   &managedCodex{Profile: os.Getenv("AGENT_COMMANDER_TEST_CREDENTIAL_PROFILE_DIR")},
		Label:   label,
	}
	j.recordWorkerCredentialProfile(t.Context(), j.managedCredentialProfile())
	// Keep the Go test process as the pane process until the parent stops it.
	_, _ = io.Copy(io.Discard, os.Stdin)
}

func TestWorkerCredentialProfileIsolatedTmux(t *testing.T) {
	tmux, err := TmuxExecutable()
	if err != nil {
		t.Skipf("tmux unavailable: %v", err)
	}
	dir, err := os.MkdirTemp("/tmp", "ac-cp-vué-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	t.Setenv("LC_ALL", "C")
	t.Setenv("TMUX_TMPDIR", dir)
	t.Setenv("AGENT_COMMANDER_TMUX", tmux)
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	stateDir := filepath.Join(dir, "state directory")
	local, err := New(stateDir, filepath.Join(dir, "api.sock"), executable)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = exec.Command(tmux, "-N", "-L", local.label, "kill-server").Run() })
	run := func(args ...string) string {
		t.Helper()
		args = append([]string{"-u", "-L", local.label, "-f", "/dev/null"}, args...)
		out, err := exec.CommandContext(t.Context(), tmux, args...).CombinedOutput()
		if err != nil {
			t.Fatalf("tmux fixture: %s (%v)", out, err)
		}
		return strings.TrimSpace(string(out))
	}
	profilePath := filepath.Join(dir, "profile directory")
	if err := os.Mkdir(profilePath, 0o700); err != nil {
		t.Fatal(err)
	}
	profile := harness.ManagedCodexProfileID(profilePath)
	if profile == "" {
		t.Fatal("the private fixture profile has no identity")
	}
	const worker = "w-bound"
	jobPath := filepath.Join(stateDir, "jobs", worker, "launch.json")
	run("new-session", "-d", "-s", worker, "-e", credentialProfileFixtureEnv+"="+local.label,
		"-e", "AGENT_COMMANDER_TEST_CREDENTIAL_PROFILE_DIR="+profilePath,
		"--", executable, "-test.run=^TestWorkerCredentialProfileFixture$", "runner", jobPath,
		";", "set-option", "-w", "-t", "="+worker+":", "remain-on-exit", "on")

	var pane workerPane
	deadline := time.Now().Add(5 * time.Second)
	for {
		if got, err := local.ResolveWorkerCredentialProfile(t.Context(), worker); err == nil {
			if got != profile {
				t.Fatal("the live runner reported a different profile")
			}
			pane, err = local.resolveWorkerPane(t.Context(), worker)
			if err != nil || pane.binding != pane.pid+":"+profile {
				t.Fatal("the option must contain only the live PID and opaque profile")
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the fixture runner did not bind its profile")
		}
		time.Sleep(20 * time.Millisecond)
	}

	reject := func() {
		t.Helper()
		if got, err := local.ResolveWorkerCredentialProfile(t.Context(), worker); got != "" || err == nil {
			t.Fatal("an unbound or inactive pane returned a credential profile")
		}
		if _, err := local.ResolveTerminal(t.Context(), worker); err != nil {
			t.Fatalf("an unbound pane cannot be viewed: %v", err)
		}
	}
	run("set-option", "-p", "-t", pane.id, workerCredentialProfileOption, pane.pid+":bad\tvalue")
	reject()
	run("set-option", "-p", "-t", pane.id, workerCredentialProfileOption, pane.binding)

	waitFor := func(dead string) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			got, err := local.resolveWorkerPane(t.Context(), worker)
			if err == nil && got.dead == dead {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("the fixture pane did not reach dead=%s: %v", dead, err)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	run("send-keys", "-t", pane.id, "C-c")
	waitFor("1")
	reject()

	// A terminal may be reused for a new process. Its inherited option
	// continues to carry the dead runner's PID until the new runner binds.
	otherRunner := filepath.Join(dir, "other runner")
	if err := os.WriteFile(otherRunner, []byte("#!/bin/sh\nexec /bin/cat\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	run("respawn-pane", "-t", pane.id, "--", otherRunner, "runner", jobPath)
	waitFor("0")
	replacement, err := local.resolveWorkerPane(t.Context(), worker)
	if err != nil || replacement.id != pane.id || replacement.pid == pane.pid {
		t.Fatalf("expected a different process in the same pane: %v", err)
	}
	run("set-option", "-p", "-t", replacement.id, workerCredentialProfileOption, pane.binding)
	reject()
}

func TestWorkerCredentialProfileRequiresLocalManagedCodex(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "profile")
	if err := os.Mkdir(profile, 0o700); err != nil {
		t.Fatal(err)
	}
	managed := job{Harness: "codex", Codex: &managedCodex{Profile: profile}}
	if managed.managedCredentialProfile() == "" {
		t.Fatal("the local managed Codex profile was not identified")
	}
	for _, tc := range []struct {
		name   string
		change func(*job)
	}{
		{"legacy", func(j *job) { j.Codex = nil }},
		{"different harness", func(j *job) { j.Harness = "claude" }},
		{"remote", func(j *job) { j.SSH = &sshProfile{} }},
		{"remote placement", func(j *job) { j.Worker.Host = "test-host" }},
		{"built-in", func(j *job) { j.BuiltinInstance = "fixture" }},
		{"registered or contributed", func(j *job) { j.RegisteredACP = &acpProfile{} }},
		{"focused proof", func(j *job) { j.FocusedProof = true }},
		{"chat reply", func(j *job) { j.Worker.ChatReplyOnly = true }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			j := managed
			tc.change(&j)
			if j.managedCredentialProfile() != "" {
				t.Fatal("a different runner was bound to the Codex profile")
			}
		})
	}
}
