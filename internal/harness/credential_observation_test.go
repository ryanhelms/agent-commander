package harness

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

func TestManagedCredentialObservationFollowsPhysicalProfile(t *testing.T) {
	f := newFixture(t)
	f.install(t, "codex")
	profile := testCodexProfile(t, f)
	f.codes["codex login status"] = 1
	f.outputs["codex login status"] = "Not logged in\n"
	m, _ := eventMonitor(t, f.env, entry(t, "codex"))
	first, _ := monitorSubscription(t, m)
	receiveMonitorValue(t, m.CredentialChanges())
	id := ManagedCodexProfileID(profile)
	if got := m.CodexCredential(); id == "" || got != (CredentialObservation{Profile: id, State: SignedOut}) {
		t.Fatalf("initial observation = %+v", got)
	}
	payload, err := json.Marshal(first)
	if err != nil || strings.Contains(string(payload), id) {
		t.Fatalf("profile identity exposed in public status: %v", err)
	}

	setProbe := func(code int, output string) {
		t.Helper()
		f.mu.Lock()
		f.codes["codex login status"] = code
		f.outputs["codex login status"] = output
		f.mu.Unlock()
		f.advance(time.Minute)
		if _, err := m.Check(t.Context(), "codex"); err != nil {
			t.Fatal(err)
		}
	}
	setProbe(2, "Could not query account")
	if got := m.CodexCredential(); got.State != SignedOut || got.Profile != id {
		t.Fatalf("unknown check replaced the previous conclusive state: %+v", got)
	}
	if err := os.Rename(profile, profile+"-previous"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(profile, 0700); err != nil {
		t.Fatal(err)
	}
	setProbe(2, "Could not query account")
	receiveMonitorValue(t, m.CredentialChanges())
	newID := ManagedCodexProfileID(profile)
	if got := m.CodexCredential(); newID == "" || newID == id || got != (CredentialObservation{Profile: newID}) {
		t.Fatalf("replacement inherited an observation: %+v", got)
	}

	setProbe(0, "Logged in using ChatGPT")
	receiveMonitorValue(t, m.CredentialChanges())
	if got := m.CodexCredential(); got != (CredentialObservation{Profile: newID, State: SignedIn}) {
		t.Fatalf("new profile signed-in observation = %+v", got)
	}
}
