package plugins

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func sharingState(t *testing.T) (string, Record) {
	t.Helper()
	state := t.TempDir()
	env := func() []string { return append(os.Environ(), fixtureMode+"=pages") }
	t.Setenv(fixtureMode, "pages")
	record, err := Install(context.Background(), state, pagePackage(t, "acme.share", nil), InstallOptions{environ: env})
	if err != nil {
		t.Fatal(err)
	}
	return state, record
}

func current(t *testing.T, state, id string) Record {
	t.Helper()
	records, err := List(state)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range records {
		if r.ID == id {
			return r
		}
	}
	t.Fatalf("%s is not installed", id)
	return Record{}
}

// Sharing a plugin's pages is off until the owner turns it on, and the
// choice lives outside installed.json, whose format does not change.
func TestPageSharingIsOffUntilTheOwnerTurnsItOn(t *testing.T) {
	state, record := sharingState(t)
	if SharesPages(state, record) {
		t.Fatal("a fresh install shares its pages")
	}
	if _, err := SetSharePages(state, "acme.absent", true); err == nil {
		t.Fatal("sharing a plugin that is not installed")
	}
	if _, err := SetSharePages(state, record.ID, true); err != nil {
		t.Fatal(err)
	}
	if !SharesPages(state, current(t, state, record.ID)) {
		t.Fatal("sharing did not turn on")
	}
	raw, err := os.ReadFile(filepath.Join(Root(state), installedName))
	if err != nil || strings.Contains(string(raw), "sharing") || strings.Contains(string(raw), "share_pages") {
		t.Fatalf("installed.json carries the choice: %v %s", err, raw)
	}
	// Enabling or disabling the plugin keeps the choice.
	if _, err := SetEnabled(state, record.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := SetEnabled(state, record.ID, true); err != nil {
		t.Fatal(err)
	}
	if !SharesPages(state, current(t, state, record.ID)) {
		t.Fatal("disable and enable lost the choice")
	}
	if _, err := SetSharePages(state, record.ID, false); err != nil {
		t.Fatal(err)
	}
	if SharesPages(state, current(t, state, record.ID)) {
		t.Fatal("sharing did not turn off")
	}
}

// A version that asks for more consent, or is signed by another key, starts
// unshared, and a rollback does not bring the choice back.
func TestPageSharingResetsWhenConsentOrKeyChanges(t *testing.T) {
	for name, change := range map[string]func(*Record){
		"new capability": func(r *Record) {
			r.Consent.Capabilities = append(r.Consent.Capabilities, ConsentItem{Kind: ConsentNetwork, Value: "example.com"})
		},
		"new key": func(r *Record) {
			r.Source = &ReleaseSource{Repository: "acme/share", PublisherKey: PublisherKey{Fingerprint: "sha256:" + strings.Repeat("b", 64)}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			state, record := sharingState(t)
			if _, err := SetSharePages(state, record.ID, true); err != nil {
				t.Fatal(err)
			}
			before := current(t, state, record.ID)
			after := before
			after.Consent = &Consent{Capabilities: append([]ConsentItem(nil), before.Consent.Capabilities...), At: before.Consent.At}
			change(&after)
			if SharesPages(state, after) {
				t.Fatal("the changed version shares its pages")
			}
			// Writing installed.json with the changed version forgets the
			// choice, so returning to the earlier version stays unshared.
			if err := saveInstalled(state, []Record{after}); err != nil {
				t.Fatal(err)
			}
			if err := saveInstalled(state, []Record{before}); err != nil {
				t.Fatal(err)
			}
			if SharesPages(state, current(t, state, record.ID)) {
				t.Fatal("a rollback brought sharing back")
			}
		})
	}
	// An unchanged update keeps the choice.
	state, record := sharingState(t)
	if _, err := SetSharePages(state, record.ID, true); err != nil {
		t.Fatal(err)
	}
	same := current(t, state, record.ID)
	same.Version = "1.0.1"
	if err := saveInstalled(state, []Record{same}); err != nil || !SharesPages(state, same) {
		t.Fatalf("an update that asks for nothing new lost the choice: %v", err)
	}
}

func TestPageSharingIsForgottenOnRemove(t *testing.T) {
	state, record := sharingState(t)
	if _, err := SetSharePages(state, record.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := Remove(state, record.ID); err != nil {
		t.Fatal(err)
	}
	t.Setenv(fixtureMode, "pages")
	env := func() []string { return append(os.Environ(), fixtureMode+"=pages") }
	again, err := Install(context.Background(), state, pagePackage(t, "acme.share", nil), InstallOptions{environ: env})
	if err != nil {
		t.Fatal(err)
	}
	if SharesPages(state, again) {
		t.Fatal("a reinstall shares its pages")
	}
}
