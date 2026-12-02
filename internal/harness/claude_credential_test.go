package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestManagedClaudeProfileIDScopesStoredSignIn(t *testing.T) {
	home := t.TempDir()
	config := filepath.Join(home, ".claude")
	if err := os.Mkdir(config, 0755); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(home, "other spelling")
	if err := os.Symlink(config, alias); err != nil {
		t.Fatal(err)
	}
	noOverrides := func(string) string { return "" }
	implicit := ManagedClaudeProfileID(home, "", noOverrides)
	explicit := ManagedClaudeProfileID(home, config, noOverrides)
	symlink := ManagedClaudeProfileID(home, alias, noOverrides)
	if implicit == "" || explicit == "" || symlink == "" || implicit == explicit || implicit == symlink || explicit == symlink {
		t.Fatal("default and each explicit selector must identify separate credential stores")
	}
	if ManagedClaudeProfileID(home, ".claude", noOverrides) != "" ||
		ManagedClaudeProfileID(home, filepath.Join(home, "missing"), noOverrides) != "" {
		t.Fatal("a relative or missing profile received a stored sign-in identity")
	}
	for _, key := range []string{
		"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN", "ANTHROPIC_BASE_URL",
		"CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY",
		"CLAUDE_CODE_USE_MANTLE", "CLAUDE_CODE_USE_ANTHROPIC_AWS", "CLAUDE_CODE_USE_ANTHROPIC_GOOGLE_CLOUD",
		"CLAUDE_CODE_PROVIDER_MANAGED_BY_HOST",
	} {
		t.Run(key, func(t *testing.T) {
			override := func(query string) string {
				if query == key {
					return "fixture"
				}
				return ""
			}
			if ManagedClaudeProfileID(home, config, override) != "" {
				t.Fatal("alternate authentication was treated as stored sign-in")
			}
		})
	}
	if err := os.Rename(config, config+"-previous"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(config, 0755); err != nil {
		t.Fatal(err)
	}
	if replacement := ManagedClaudeProfileID(home, config, noOverrides); replacement == "" || replacement == explicit {
		t.Fatal("replacement retained the previous directory's stored sign-in identity")
	}
}

func TestClaudeCredentialObservationFollowsConclusiveKeychainChanges(t *testing.T) {
	f := newFixture(t)
	f.install(t, "claude")
	profile := filepath.Join(f.home, "team config")
	if err := os.Mkdir(profile, 0755); err != nil {
		t.Fatal(err)
	}
	f.vars["CLAUDE_CONFIG_DIR"] = profile
	const command = "claude auth status --json"
	f.outputs[command] = `{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"firstParty"}`
	m, watch := eventMonitor(t, f.env, entry(t, "claude"))
	first, updates := monitorSubscription(t, m)
	receiveMonitorValue(t, m.CredentialChanges())
	id := ManagedClaudeProfileID(f.home, profile, f.env.Getenv)
	codex, claude := m.WorkerCredentials()
	if id == "" || codex != (CredentialObservation{}) || claude != (CredentialObservation{Profile: id, State: SignedIn}) {
		t.Fatalf("initial private observations = Codex %+v, Claude %+v", codex, claude)
	}
	payload, err := json.Marshal(first)
	if err != nil || strings.Contains(string(payload), id) {
		t.Fatalf("profile identity exposed in public status: %v", err)
	}

	change := func(output string, public string) {
		t.Helper()
		f.mu.Lock()
		f.outputs[command] = output
		f.mu.Unlock()
		f.advance(time.Minute)
		watch.keychain.Store(true)
		wakeMonitor(watch.changes)
		if got := receiveMonitorValue(t, updates)[0].Auth.State; got != public {
			t.Fatalf("public auth state = %s, want %s", got, public)
		}
	}

	change(`{"loggedIn":false,"authMethod":"none","apiProvider":"firstParty"}`, SignedOut)
	receiveMonitorValue(t, m.CredentialChanges())
	if got := m.ClaudeCredential(); got != (CredentialObservation{Profile: id, State: SignedOut}) {
		t.Fatalf("revocation observation = %+v", got)
	}

	change(`{"error":"temporary fixture failure"}`, Unknown)
	if got := m.ClaudeCredential(); got != (CredentialObservation{Profile: id, State: SignedOut}) {
		t.Fatalf("inconclusive probe replaced a known lapse: %+v", got)
	}

	change(`{"loggedIn":true,"authMethod":"api_key","apiProvider":"firstParty"}`, SignedIn)
	receiveMonitorValue(t, m.CredentialChanges())
	if got := m.ClaudeCredential(); got != (CredentialObservation{}) {
		t.Fatalf("alternate method retained stored sign-in evidence: %+v", got)
	}

	change(`{"loggedIn":false,"authMethod":"none","apiProvider":"bedrock"}`, SignedOut)
	if got := m.ClaudeCredential(); got != (CredentialObservation{}) {
		t.Fatalf("alternate provider advertised stored sign-in evidence: %+v", got)
	}

	change(`{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"firstParty"}`, SignedIn)
	receiveMonitorValue(t, m.CredentialChanges())
	change(`{"loggedIn":false,"authMethod":"none","apiProvider":"firstParty"}`, SignedOut)
	receiveMonitorValue(t, m.CredentialChanges())
	change(`{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"firstParty","apiKeySource":123}`, SignedIn)
	if got := m.ClaudeCredential(); got != (CredentialObservation{Profile: id, State: SignedOut}) {
		t.Fatalf("invalid API key source replaced a known lapse: %+v", got)
	}
	change(`{"loggedIn":false,"authMethod":"claude.ai","apiProvider":"firstParty","apiKeySource":"fixture"}`, SignedOut)
	receiveMonitorValue(t, m.CredentialChanges())
	if got := m.ClaudeCredential(); got != (CredentialObservation{}) {
		t.Fatalf("explicit API key source retained a stored sign-in observation: %+v", got)
	}
}

func TestClaudeCredentialObservationExpiresWithoutFilesystemEvents(t *testing.T) {
	f := newFixture(t)
	f.install(t, "claude")
	if err := os.Mkdir(filepath.Join(f.home, ".claude"), 0755); err != nil {
		t.Fatal(err)
	}
	f.env.Now = time.Now
	expiry := time.Now().Add(time.Second).UTC().Format(time.RFC3339Nano)
	f.outputs["claude auth status --json"] = fmt.Sprintf(`{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"firstParty","loginExpiresAt":%q}`, expiry)
	m, _ := eventMonitor(t, f.env, entry(t, "claude"))
	monitorSubscription(t, m)
	receiveMonitorValue(t, m.CredentialChanges())
	initial := m.ClaudeCredential()
	if initial.Profile == "" || initial.State != SignedIn {
		t.Fatalf("initial expiring observation = %+v", initial)
	}
	receiveMonitorValue(t, m.CredentialChanges())
	if got := m.ClaudeCredential(); got != (CredentialObservation{Profile: initial.Profile, State: Expired}) {
		t.Fatalf("timed expiry observation = %+v", got)
	}
}

func TestClaudeCredentialObservationRejectsProfileReplacedDuringProbe(t *testing.T) {
	f := newFixture(t)
	f.install(t, "claude")
	profile := filepath.Join(f.home, "managed")
	if err := os.Mkdir(profile, 0755); err != nil {
		t.Fatal(err)
	}
	f.vars["CLAUDE_CONFIG_DIR"] = profile
	f.outputs["claude auth status --json"] = `{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"firstParty"}`
	var replace atomic.Bool
	run := f.env.Run
	f.env.Run = func(ctx context.Context, dir string, env []string, argv ...string) ([]byte, int, error) {
		if strings.Join(argv[1:], " ") == "auth status --json" && replace.CompareAndSwap(true, false) {
			if err := os.Rename(profile, profile+"-previous"); err != nil {
				return nil, 0, err
			}
			if err := os.Mkdir(profile, 0755); err != nil {
				return nil, 0, err
			}
			return []byte(`{"loggedIn":false,"authMethod":"none","apiProvider":"firstParty"}`), 1, nil
		}
		return run(ctx, dir, env, argv...)
	}
	m, _ := eventMonitor(t, f.env, entry(t, "claude"))
	monitorSubscription(t, m)
	receiveMonitorValue(t, m.CredentialChanges())
	initial := m.ClaudeCredential()
	replace.Store(true)
	f.advance(time.Minute)
	status, err := m.Check(t.Context(), "claude")
	if err != nil || status.Auth.State != Unknown {
		t.Fatalf("raced profile probe = %+v, %v", status.Auth, err)
	}
	receiveMonitorValue(t, m.CredentialChanges())
	if got := m.ClaudeCredential(); got != (CredentialObservation{}) {
		t.Fatalf("the replacement learned the former profile's sign-out: %+v", got)
	}

	f.advance(minSpacing)
	wakeMonitor(m.statusChanged)
	receiveMonitorValue(t, m.CredentialChanges())
	current := m.ClaudeCredential()
	if current.Profile == "" || current.Profile == initial.Profile || current.State != SignedIn {
		t.Fatalf("scheduled check did not observe the new profile: %+v", current)
	}
}
