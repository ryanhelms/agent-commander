package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agentcommander/internal/service"
)

// harnessFixture is a set of fake executables and a clean launch environment.
// Nothing here starts a provider.
type harnessFixture struct {
	l                     *Local
	bin, acpBin, checkout string
	codexProfile          string
}

func newHarnessFixture(t *testing.T) harnessFixture {
	t.Helper()
	bin, harnessDir, checkout := t.TempDir(), t.TempDir(), t.TempDir()
	acpBin := filepath.Join(harnessDir, "node_modules", ".bin")
	if err := os.MkdirAll(acpBin, 0700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{
		filepath.Join(bin, "claude"), filepath.Join(bin, "codex"), filepath.Join(bin, "node"),
		filepath.Join(acpBin, "claude-agent-acp"), filepath.Join(acpBin, "codex-acp"),
	} {
		if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, key := range []string{
		"AGENT_COMMANDER_RUNTIME", "AGENT_COMMANDER_CLAUDE", "AGENT_COMMANDER_CLAUDE_ACP", "AGENT_COMMANDER_CODEX_ACP",
		"AGENT_COMMANDER_CODEX", "AGENT_COMMANDER_CODEX_PROFILE", "AGENT_COMMANDER_FOCUSED_PROOF",
		"AGENT_COMMANDER_MCP_OVER_ACP", "AGENT_COMMANDER_ACP_ELICITATION", "AGENT_COMMANDER_SSH_HOST",
		"AGENT_COMMANDER_SSH_LOCAL_CHECKOUT", "AGENT_COMMANDER_SSH_CHECKOUT", "AGENT_COMMANDER_SSH_ADAPTER",
		"AGENT_COMMANDER_SSH_AGENTCTL", "AGENT_COMMANDER_SSH_CONFIG", "AGENT_COMMANDER_SSH_MODE",
	} {
		t.Setenv(key, "")
	}
	t.Setenv("PATH", bin)
	t.Setenv("AGENT_ACP_HARNESS_DIR", harnessDir)
	t.Setenv("AGENT_COMMANDER_NODE", filepath.Join(bin, "node"))
	t.Setenv("HOME", t.TempDir())
	state := t.TempDir()
	l, err := New(state, filepath.Join(state, "service.sock"), filepath.Join(bin, "agentctl"))
	if err != nil {
		t.Fatal(err)
	}
	profile := filepath.Join(t.TempDir(), "codex-profile")
	if err := os.Mkdir(profile, 0700); err != nil {
		t.Fatal(err)
	}
	profile, err = filepath.EvalSymlinks(profile)
	if err != nil {
		t.Fatal(err)
	}
	return harnessFixture{l: l, bin: bin, acpBin: acpBin, checkout: checkout, codexProfile: profile}
}

func (f harnessFixture) spec(client string) service.LaunchSpec {
	return service.LaunchSpec{ID: "worker", RunID: "run", Role: "worker", Name: "Worker", Path: f.checkout, Client: client}
}

func (f harnessFixture) job(w service.LaunchSpec) job {
	return job{Worker: w, Socket: f.l.socket, Executable: f.l.executable, Label: f.l.label}
}

func (f harnessFixture) configureSSH(t *testing.T) sshProfile {
	t.Helper()
	p := sshProfile{Host: "lab", LocalCheckout: f.checkout, Checkout: "/srv/checkout",
		Adapter: "/opt/acp/claude-agent-acp", Agentctl: "/opt/bin/agentctl"}
	t.Setenv("AGENT_COMMANDER_SSH_HOST", p.Host)
	t.Setenv("AGENT_COMMANDER_SSH_LOCAL_CHECKOUT", p.LocalCheckout)
	t.Setenv("AGENT_COMMANDER_SSH_CHECKOUT", p.Checkout)
	t.Setenv("AGENT_COMMANDER_SSH_ADAPTER", p.Adapter)
	t.Setenv("AGENT_COMMANDER_SSH_AGENTCTL", p.Agentctl)
	return p
}

func (f harnessFixture) configureCodex(t *testing.T) managedCodex {
	t.Setenv("AGENT_COMMANDER_CODEX_PROFILE", f.codexProfile)
	t.Setenv("AGENT_COMMANDER_CODEX", filepath.Join(f.bin, "codex"))
	return managedCodex{Profile: f.codexProfile, Executable: filepath.Join(f.bin, "codex")}
}

func sameLaunchRecord(t *testing.T, name string, got, want job) {
	t.Helper()
	g, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	w, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(g, w) {
		t.Errorf("%s launch record changed:\n got %s\nwant %s", name, g, w)
	}
}

// The launch record is persisted and feeds the provider binding fingerprint,
// so every harness path must write the same record through the harness point
// as the old launch chain did, field for field.
func TestHarnessPointWritesTheSameLaunchRecords(t *testing.T) {
	t.Run("Claude ACP", func(t *testing.T) {
		f := newHarnessFixture(t)
		for _, client := range []string{"", "claude", " Claude Code "} {
			w := f.spec(client)
			got, err := f.l.prepareLaunch(w)
			if err != nil {
				t.Fatal(err)
			}
			want := f.job(w)
			want.Adapter, want.Harness, want.NodePath = filepath.Join(f.acpBin, "claude-agent-acp"), "claude", f.bin
			sameLaunchRecord(t, "Claude ACP "+client, got, want)
		}
	})
	t.Run("Claude CLI rollback", func(t *testing.T) {
		f := newHarnessFixture(t)
		t.Setenv("AGENT_COMMANDER_RUNTIME", "legacy")
		w := f.spec("claude")
		got, err := f.l.prepareLaunch(w)
		if err != nil {
			t.Fatal(err)
		}
		want := f.job(w)
		want.Claude = filepath.Join(f.bin, "claude")
		sameLaunchRecord(t, "Claude CLI", got, want)
	})
	t.Run("focused proof", func(t *testing.T) {
		f := newHarnessFixture(t)
		t.Setenv("AGENT_COMMANDER_FOCUSED_PROOF", "1")
		w := f.spec("claude")
		got, err := f.l.prepareLaunch(w)
		if err != nil {
			t.Fatal(err)
		}
		want := f.job(w)
		want.Claude, want.FocusedProof = filepath.Join(f.bin, "claude"), true
		sameLaunchRecord(t, "focused proof", got, want)
	})
	t.Run("legacy Claude coordinator reattach", func(t *testing.T) {
		f := newHarnessFixture(t)
		t.Setenv("AGENT_COMMANDER_FOCUSED_PROOF", "1")
		w := f.spec("codex")
		w.Role = "coordinator"
		w.Reattach = &service.ReattachSpec{Ref: service.NativeSession{HarnessInstance: service.LegacyClaudeHarness, SessionID: "s"}}
		got, err := f.l.prepareLaunch(w)
		if err != nil {
			t.Fatal(err)
		}
		want := f.job(w)
		want.Claude = filepath.Join(f.bin, "claude")
		sameLaunchRecord(t, "legacy reattach", got, want)
	})
	t.Run("Claude over SSH", func(t *testing.T) {
		f := newHarnessFixture(t)
		t.Setenv("AGENT_COMMANDER_FOCUSED_PROOF", "1")
		p := f.configureSSH(t)
		w := f.spec("claude")
		w.Host, w.Worktree = p.Host, p.Checkout
		got, err := f.l.prepareLaunch(w)
		if err != nil {
			t.Fatal(err)
		}
		want := f.job(w)
		want.Adapter, want.Harness, want.NodePath, want.SSH = "/usr/bin/ssh", "claude", f.bin, &p
		sameLaunchRecord(t, "SSH", got, want)
		// SSH serves every client on a remote host, so a builtin selector
		// still meets the SSH refusal.
		w.Client = "builtin:example"
		if _, err := f.l.prepareLaunch(w); err == nil || err.Error() != `managed client "builtin:example" is unavailable on SSH` {
			t.Fatalf("builtin over SSH: %v", err)
		}
	})
	t.Run("managed Codex", func(t *testing.T) {
		f := newHarnessFixture(t)
		codex := f.configureCodex(t)
		w := f.spec(" Codex")
		got, err := f.l.prepareLaunch(w)
		if err != nil {
			t.Fatal(err)
		}
		want := f.job(w)
		want.Adapter, want.Harness, want.NodePath, want.Codex = filepath.Join(f.acpBin, "codex-acp"), "codex", f.bin, &codex
		sameLaunchRecord(t, "Codex", got, want)
	})
	t.Run("a registered profile named codex wins", func(t *testing.T) {
		f := newHarnessFixture(t)
		f.configureCodex(t)
		command := filepath.Join(f.bin, "codex")
		f.l.acpProfiles = map[string]acpProfile{}
		f.l.acpProfiles["codex"] = acpProfile{Command: command, Args: []string{"acp"}}
		resolved, _ := filepath.EvalSymlinks(command)
		w := f.spec("codex")
		got, err := f.l.prepareLaunch(w)
		if err != nil {
			t.Fatal(err)
		}
		want := f.job(w)
		want.Adapter, want.Harness, want.NodePath = resolved, "codex", f.bin
		want.RegisteredACP = &acpProfile{Command: resolved, Args: []string{"acp"}}
		sameLaunchRecord(t, "registered codex", got, want)
	})
	t.Run("refusals", func(t *testing.T) {
		f := newHarnessFixture(t)
		for client, message := range map[string]string{
			"gemini":        "managed provider unavailable: gemini",
			"codex":         "managed Codex requires AGENT_COMMANDER_CODEX_PROFILE to point to a dedicated signed-in profile",
			"builtin:nope":  `built-in adapter "nope" is unavailable in this Commander build`,
			"unknown-thing": "managed provider unavailable: unknown-thing",
		} {
			if _, err := f.l.prepareLaunch(f.spec(client)); err == nil || err.Error() != message {
				t.Errorf("%s: %v, want %q", client, err, message)
			}
		}
		t.Setenv("AGENT_COMMANDER_RUNTIME", "legacy")
		if _, err := f.l.prepareLaunch(f.spec("codex")); err == nil || err.Error() != "managed provider unavailable: codex" {
			t.Errorf("legacy Codex: %v", err)
		}
	})
}

func TestHarnessPointKeepsClientChecks(t *testing.T) {
	f := newHarnessFixture(t)
	for client, message := range map[string]string{
		"claude": "",
		"Claude": "",
		"gemini": "managed provider unavailable: gemini",
		"codex":  "managed Codex requires AGENT_COMMANDER_CODEX_PROFILE to point to a dedicated signed-in profile",
	} {
		if err := f.l.CheckClient(client); message == "" && err != nil || message != "" && (err == nil || err.Error() != message) {
			t.Errorf("CheckClient(%s) = %v, want %q", client, err, message)
		}
	}
	coding := "coding assignments require managed Claude or Codex ACP"
	for client, message := range map[string]string{
		"claude": "", "claude code": "", "": coding, "gemini": coding,
		"codex": "managed Codex requires AGENT_COMMANDER_CODEX_PROFILE to point to a dedicated signed-in profile",
	} {
		if err := f.l.CheckCodingClient(client); message == "" && err != nil || message != "" && (err == nil || err.Error() != message) {
			t.Errorf("CheckCodingClient(%s) = %v, want %q", client, err, message)
		}
	}
	t.Setenv("AGENT_COMMANDER_RUNTIME", "legacy")
	if err := f.l.CheckCodingClient("claude"); err == nil || err.Error() != coding {
		t.Errorf("legacy coding check: %v", err)
	}
}

func TestFreshClientUsesSettingsIDForTheSelectedHarness(t *testing.T) {
	f := newHarnessFixture(t)
	f.configureCodex(t)
	installPluginHarness(t, f.l.stateDir, "1.0.0", "#!/bin/sh\n")
	f.l.acpProfiles = map[string]acpProfile{"separate-provider": {Command: filepath.Join(f.acpBin, "claude-agent-acp")}}
	for _, tc := range []struct {
		client string
		chat   bool
		want   string
	}{
		{client: "", want: "claude"},
		{client: " Claude Code ", want: "claude"},
		{client: " CoDeX ", want: "codex"},
		{client: "claude", chat: true, want: "claude"},
		{client: "codex", chat: true, want: "codex"},
		{client: " CoDeX ", chat: true, want: "claude"},
		{client: "separate-provider", chat: true, want: "claude"},
		{client: " ACME.Echo.Agent ", want: "acme.echo.agent"},
		{client: "separate-provider"},
	} {
		if id, err := f.l.CheckFreshClient(tc.client, tc.chat); id != tc.want || err != nil {
			t.Errorf("CheckFreshClient(%q, %v) = %q, %v, want %q", tc.client, tc.chat, id, err, tc.want)
		}
	}
	if id, err := f.l.CheckFreshClient("builtin:missing-test-adapter", false); id != "" || err == nil {
		t.Fatalf("explicit built-in selection acquired catalog settings: %q, %v", id, err)
	}
}

// Persisted harness instances keep resolving to the same history reader.
func TestHarnessPointKeepsPersistedHistoryBindings(t *testing.T) {
	f := newHarnessFixture(t)
	for instance, want := range map[string]string{
		"local-claude": "available", "local-claude-cli": "available", "local-codex": "available",
		"local-managed-codex-0123": "available", "ssh-lab-claude": "available",
		"ssh-lab-codex": "unavailable", "local-gemini": "unavailable", "local-profile-x": "unavailable", "remote": "unavailable",
	} {
		if got := f.l.ProviderHistoryAvailability(service.NativeSession{HarnessInstance: instance, SessionID: "s"}); got != want {
			t.Errorf("%s availability = %s, want %s", instance, got, want)
		}
	}
	for instance, message := range map[string]string{
		"local-claude": "", "local-claude-cli": "", "local-codex": "",
		"local-managed-codex-0123": "native history is unavailable for this managed Codex profile",
		"ssh-lab-claude":           "native history is unavailable for this SSH binding",
		"remote":                   "native history is unavailable for this SSH binding",
		"local-gemini":             "native history is unavailable for this harness",
	} {
		rt, _, err := f.l.openNativeHistory(service.NativeSession{HarnessInstance: instance, SessionID: "s"}, f.checkout)
		if rt != nil {
			rt.Close()
		}
		if message == "" && err != nil || message != "" && (err == nil || err.Error() != message) {
			t.Errorf("%s history: %v, want %q", instance, err, message)
		}
	}
	codex := f.configureCodex(t)
	rt, _, err := f.l.openNativeHistory(service.NativeSession{HarnessInstance: codex.instance(), SessionID: "s"}, f.checkout)
	if err != nil {
		t.Fatalf("managed Codex history: %v", err)
	}
	rt.Close()
	p := f.configureSSH(t)
	rt, _, err = f.l.openNativeHistory(service.NativeSession{HarnessInstance: p.harnessInstance(), SessionID: "s"}, p.Checkout)
	if err != nil {
		t.Fatalf("SSH history: %v", err)
	}
	rt.Close()

	unavailable, err := f.l.ReadNativeJournalPage(context.Background(), service.NativeSession{HarnessInstance: "ssh-lab-claude", SessionID: "s"}, f.checkout, "", 1)
	if err != nil || !strings.Contains(string(unavailable), "No supplementary journal reader is configured for this harness") {
		t.Fatalf("SSH journal = %s, %v", unavailable, err)
	}
	if _, err := f.l.ReadNativeJournalPage(context.Background(), service.NativeSession{HarnessInstance: "local-managed-codex-0123", SessionID: "s"}, f.checkout, "", 1); err == nil ||
		err.Error() != "native journal is unavailable for this managed Codex profile" {
		t.Fatalf("mismatched Codex journal: %v", err)
	}
}

func TestHarnessPointKeepsHostHistoryChecks(t *testing.T) {
	newHarnessFixture(t)
	for _, instance := range []string{"local-claude", "ssh-lab-codex", "ssh-bad alias-claude", "local-managed-codex-0123"} {
		query, _ := json.Marshal(sshHistoryQuery{"/srv/checkout", instance, "s", "", 1})
		err := RunSSHHistory(context.Background(), bytes.NewReader(query), &bytes.Buffer{})
		if err == nil || err.Error() != "invalid SSH history session reference or page" {
			t.Errorf("%s: %v", instance, err)
		}
	}
}

// Each contribution supplies both halves, and no two read the same persisted
// instance.
func TestHarnessPointContributionsAreWhole(t *testing.T) {
	var ids []string
	for _, h := range harnessContributions() {
		ids = append(ids, h.id)
		if h.prepare == nil || h.serves == nil || h.check == nil || h.runs == nil || h.config == nil || h.reads == nil || h.history == nil {
			t.Errorf("%s is missing its launcher or its history reader", h.id)
		}
	}
	if strings.Join(ids, ",") != "claude,codex" {
		t.Fatalf("contributions = %v", ids)
	}
	for _, instance := range []string{"local-claude", "local-claude-cli", "ssh-lab-claude", "local-codex", "local-managed-codex-0123"} {
		var readers []string
		for _, h := range harnessContributions() {
			if h.reads(instance) {
				readers = append(readers, h.id)
			}
		}
		if len(readers) != 1 {
			t.Errorf("%s is read by %v", instance, readers)
		}
	}
}
