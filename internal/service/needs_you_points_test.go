package service

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"agentcommander/internal/contributions"
	"agentcommander/internal/plugins"
)

func TestNeedsYouPointPublishesGuardFixture(t *testing.T) {
	registry := contributions.New()
	if err := registerSystemPluginPoints(registry); err != nil {
		t.Fatal(err)
	}
	if !registry.IsSystem("commander.needs_you") {
		t.Fatal("Needs You was not registered as a service system plugin")
	}
	raw, err := os.ReadFile("../../examples/plugins/demo/fixtures/guard/plugin.json")
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := plugins.ParseManifest(raw)
	if err != nil {
		t.Fatal(err)
	}
	record := plugins.Record{ID: manifest.ID, Version: manifest.Version, Contributes: manifest.Contributes}
	byPoint, err := record.Contributions(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	owner := contributions.Owner{ID: record.ID, Version: record.Version}
	if _, err := registry.Put(owner, byPoint); err != nil {
		t.Fatal(err)
	}
	if problems := registry.Problems(owner.ID); len(problems) != 0 {
		t.Fatalf("guard fixture contributions held back: %v", problems)
	}
	for _, entry := range registry.Snapshot().Contributions {
		if entry.Point == needsYouRequestKindPoint && entry.Owner == owner.ID && !entry.System {
			var kind struct {
				Tool    string            `json:"tool"`
				Urgency string            `json:"urgency"`
				Verbs   map[string]string `json:"verbs"`
			}
			if err := json.Unmarshal(entry.Value, &kind); err != nil {
				t.Fatal(err)
			}
			if kind.Tool != "qa.guard.note_write" || kind.Urgency != "urgent" ||
				kind.Verbs["allow"] != "Write QA note" || kind.Verbs["deny"] != "Keep notes unchanged" {
				t.Fatalf("unexpected request kind %s", entry.Value)
			}
			return
		}
	}
	t.Fatal("the guard's request kind did not reach the snapshot")
}

func TestNeedsYouPointRejectsInvalidDisplayMetadata(t *testing.T) {
	registry := contributions.New()
	if err := registerNeedsYouPoints(registry); err != nil {
		t.Fatal(err)
	}
	owner := contributions.Owner{ID: "qa.guard", Version: "1.0.0"}
	byPoint := map[string][]json.RawMessage{
		needsYouRequestKindPoint: {
			json.RawMessage(`{"tool":"qa.guard.note_write"}`),
			json.RawMessage(`{"urgency":"urgent"}`),
			json.RawMessage(`{"tool":"qa.guard.*"}`),
			json.RawMessage(`{"tool":"qa.guard.note_write","urgency":"asap"}`),
			json.RawMessage(`{"tool":"qa.guard.note_write","answer":"allow"}`),
			json.RawMessage(`{"tool":"qa.guard.note_write","verbs":{"always_allow":"Always allow"}}`),
			json.RawMessage(`{"tool":"qa.guard.note_write","verbs":{"allow":"   "}}`),
			json.RawMessage(`{"tool":"qa.guard.note_write","verbs":{"deny":"Refuse\nthis"}}`),
			json.RawMessage(`{"tool":"qa.guard.note_write","verbs":{"deny":"` + strings.Repeat("x", 65) + `"}}`),
		},
	}
	if _, err := registry.Put(owner, byPoint); err != nil {
		t.Fatal(err)
	}
	problems := registry.Problems(owner.ID)
	if want := len(byPoint[needsYouRequestKindPoint]) - 1; len(problems) != want {
		t.Fatalf("want %d invalid entries held back, got %v", want, problems)
	}
	for i, problem := range problems {
		if problem.Entry != i+1 || problem.Waiting || problem.Point != needsYouRequestKindPoint {
			t.Errorf("unexpected problem: %+v", problem)
		}
	}
	if got := registry.Snapshot().Contributions; len(got) != 1 || string(got[0].Value) != string(byPoint[needsYouRequestKindPoint][0]) {
		t.Fatalf("unexpected published entries: %+v", got)
	}
}
