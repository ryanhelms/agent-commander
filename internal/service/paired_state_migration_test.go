package service

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agentcommander.network/hostkit/privatestore"
)

const pairedTestSection = `{"format":1,"plugin":"commander.workspaces","section":"commander.workspaces.catalog","version":1,"value":{"personal_workspace":{"id":"ws-1","name":"Personal"},"project_roots":{"p-1":{"host":"relative"}}}}`

type pairedTestSource struct {
	core, section             []byte
	coreExists, sectionExists bool
	onCore, onSection         func()
}

func (s *pairedTestSource) ReadEntry(_ string, _ int64) ([]byte, bool, error) {
	if s.onCore != nil {
		s.onCore()
	}
	return bytes.Clone(s.core), s.coreExists, nil
}
func (s *pairedTestSource) ReadNestedEntry(_ []string, _ string, _ int64) ([]byte, bool, error) {
	if s.onSection != nil {
		s.onSection()
	}
	return bytes.Clone(s.section), s.sectionExists, nil
}

func TestLegacyStatePairExactBytesAndMissingSection(t *testing.T) {
	for _, present := range []bool{false, true} {
		source := &pairedTestSource{core: []byte(" \n{\"runs\":[],\"personal_workspace\":{\"id\":\"stale\",\"name\":\"Old\"},\"future\":[null]}\n"), coreExists: true, sectionExists: present}
		if present {
			source.section = []byte(" \n" + pairedTestSection + "\n")
		}
		store := &credentialTestStore{}
		status, err := stageLegacyStatePair(store, source)
		want := LegacyCrossReferencesUnavailable
		if present {
			want = LegacyCrossReferencesInconsistent
		}
		if err != nil || status.WorkspaceSectionPresent != present || status.CrossReferences != want {
			t.Fatalf("status: %+v %v", status, err)
		}
		if len(store.value) < pairedStateHeaderSize || string(store.value[:8]) != pairedStateMagic || (store.value[8] == 1) != present {
			t.Fatal("bad frame header")
		}
		coreLen, sectionLen := int(binary.BigEndian.Uint64(store.value[9:17])), int(binary.BigEndian.Uint64(store.value[17:25]))
		if coreLen != len(source.core) || sectionLen != len(source.section) || !bytes.Equal(store.value[pairedStateHeaderSize:pairedStateHeaderSize+coreLen], source.core) || !bytes.Equal(store.value[pairedStateHeaderSize+coreLen:], source.section) {
			t.Fatal("frame changed source bytes")
		}
		if _, err := inspectLegacyStatePair(store, source); err != nil {
			t.Fatal(err)
		}
		if _, err := stageLegacyStatePair(store, source); err != nil {
			t.Fatal(err)
		}
		store.value[0] ^= 1
		if _, err := inspectLegacyStatePair(store, source); !errors.Is(err, ErrLegacyPairStageMismatch) {
			t.Fatalf("corrupt frame: %v", err)
		}
	}
}

func TestLegacyStatePairRejectsBadSources(t *testing.T) {
	for _, section := range []string{
		`null`,
		strings.Replace(pairedTestSection, `"plugin":"commander.workspaces"`, `"plugin":"commander.workspaces","PLUGIN":"commander.workspaces"`, 1),
		strings.Replace(pairedTestSection, `"ws-1"`, `"\ud800"`, 1),
	} {
		source := &pairedTestSource{core: []byte(`{"runs":[]}`), coreExists: true, section: []byte(section), sectionExists: true}
		store := &credentialTestStore{}
		if _, err := stageLegacyStatePair(store, source); err == nil || store.exists {
			t.Fatal("invalid section was staged")
		}
	}
	source := &pairedTestSource{core: []byte(`{"runs":[null]}`), coreExists: true}
	if _, err := stageLegacyStatePair(&credentialTestStore{}, source); err == nil {
		t.Fatal("invalid core was staged")
	}
	source.coreExists = false
	if _, err := stageLegacyStatePair(&credentialTestStore{}, source); !errors.Is(err, ErrServiceStateSourceMissing) {
		t.Fatalf("missing core: %v", err)
	}
}

func TestLegacyStatePairSourceChanges(t *testing.T) {
	for _, change := range []string{"core", "section", "appearance", "disappearance"} {
		t.Run(change, func(t *testing.T) {
			source := &pairedTestSource{core: []byte(`{"runs":[]}`), coreExists: true, section: []byte(pairedTestSection), sectionExists: true}
			if change == "appearance" {
				source.section, source.sectionExists = nil, false
			}
			store := &credentialTestStore{beforeCommit: func() {
				switch change {
				case "core":
					source.core = []byte(`{"runs":[],"new":true}`)
				case "section":
					source.section = append(bytes.Clone(source.section), ' ')
				case "appearance":
					source.section, source.sectionExists = []byte(pairedTestSection), true
				case "disappearance":
					source.section, source.sectionExists = nil, false
				}
			}}
			if _, err := stageLegacyStatePair(store, source); !errors.Is(err, ErrLegacyPairSourceChanged) {
				t.Fatalf("changed source: %v", err)
			}
			if !store.exists {
				t.Fatal("post-write failure did not retain stage")
			}
			if _, err := inspectLegacyStatePair(store, source); !errors.Is(err, ErrLegacyPairStageMismatch) {
				t.Fatalf("mismatched stage: %v", err)
			}
		})
	}
}

func TestLegacyStatePairInspectDetectsConcurrentChange(t *testing.T) {
	source := &pairedTestSource{core: []byte(`{"runs":[]}`), coreExists: true, section: []byte(pairedTestSection), sectionExists: true}
	store := &credentialTestStore{}
	if _, err := stageLegacyStatePair(store, source); err != nil {
		t.Fatal(err)
	}
	reads := 0
	source.onSection = func() {
		reads++
		if reads == 2 {
			source.section = append(source.section, ' ')
		}
	}
	if _, err := inspectLegacyStatePair(store, source); !errors.Is(err, ErrLegacyPairSourceChanged) {
		t.Fatalf("inspection source change: %v", err)
	}
}

func TestLegacyStatePairFrameBounds(t *testing.T) {
	core := bytes.Repeat([]byte{'a'}, serviceStateMigrationLimit-pairedStateHeaderSize)
	frame, err := encodeLegacyStatePair(core, nil, false)
	if err != nil || len(frame) != serviceStateMigrationLimit {
		t.Fatalf("exact boundary: %v", err)
	}
	if _, err := encodeLegacyStatePair(core, []byte("x"), true); err == nil {
		t.Fatal("accepted oversized pair")
	}
	if _, err := encodeLegacyStatePair(nil, []byte("x"), false); err == nil {
		t.Fatal("accepted bytes for absent section")
	}
	section := []byte(pairedTestSection)
	core = append([]byte(`{"runs":[]}`), bytes.Repeat([]byte(" "), serviceStateMigrationLimit-pairedStateHeaderSize-len(section)-len(`{"runs":[]}`))...)
	source := &pairedTestSource{core: core, coreExists: true, section: section, sectionExists: true}
	store := &credentialTestStore{}
	if _, err := stageLegacyStatePair(store, source); err != nil || len(store.value) != serviceStateMigrationLimit {
		t.Fatalf("stage exact boundary: %v", err)
	}
	source.core = append(source.core, ' ')
	if _, err := stageLegacyStatePair(&credentialTestStore{}, source); err == nil {
		t.Fatal("accepted oversized staged pair")
	}
}

func TestLegacyStatePairRealCheckout(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home, checkout := filepath.Join(base, "home"), filepath.Join(base, "checkout")
	for _, dir := range []string{home, checkout, filepath.Join(checkout, ".git"), filepath.Join(checkout, "plugin-state"), filepath.Join(checkout, "plugin-state", "commander.workspaces")} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	core, section := []byte(`{"runs":[],"unknown":null}`), []byte(pairedTestSection)
	corePath := filepath.Join(checkout, "state.json")
	sectionPath := filepath.Join(checkout, "plugin-state", "commander.workspaces", workspaceSectionID+".json")
	if err := os.WriteFile(corePath, core, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sectionPath, section, 0600); err != nil {
		t.Fatal(err)
	}
	store := newServiceStateStageTestStore(t, checkout)
	defer store.Close()
	status, err := StageLegacyServiceWorkspaceState(store, checkout)
	if err != nil || !status.WorkspaceSectionPresent || status.CrossReferences != LegacyCrossReferencesInconsistent {
		t.Fatalf("stage: %+v %v", status, err)
	}
	if _, err := InspectLegacyServiceWorkspaceState(store, checkout); err != nil {
		t.Fatal(err)
	}
	gotCore, err := os.ReadFile(corePath)
	if err != nil || !bytes.Equal(gotCore, core) {
		t.Fatal("core source changed")
	}
	gotSection, err := os.ReadFile(sectionPath)
	if err != nil || !bytes.Equal(gotSection, section) {
		t.Fatal("section source changed")
	}
	entries, err := os.ReadDir(checkout)
	if err != nil || len(entries) != 3 {
		t.Fatal("unexpected checkout entry")
	}
	sectionEntries, err := os.ReadDir(filepath.Dir(sectionPath))
	if err != nil || len(sectionEntries) != 1 || sectionEntries[0].Name() != workspaceSectionID+".json" {
		t.Fatal("unexpected section entry")
	}
	other := filepath.Join(base, "other")
	if err := os.Mkdir(other, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := StageLegacyServiceWorkspaceState(store, other); !errors.Is(err, privatestore.ErrInstanceReplaced) {
		t.Fatalf("wrong enrolled instance: %v", err)
	}
	if err := os.Rename(sectionPath, sectionPath+".saved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(sectionPath+".saved", sectionPath); err != nil {
		t.Fatal(err)
	}
	if _, err := InspectLegacyServiceWorkspaceState(store, checkout); err == nil {
		t.Fatal("section symlink accepted")
	}
}

func TestLegacyStatePairRealMissingSection(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home, checkout := filepath.Join(base, "home"), filepath.Join(base, "checkout")
	for _, dir := range []string{home, checkout, filepath.Join(checkout, ".git")} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	if err := os.WriteFile(filepath.Join(checkout, "state.json"), []byte(`{"runs":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	store := newServiceStateStageTestStore(t, checkout)
	defer store.Close()
	status, err := StageLegacyServiceWorkspaceState(store, checkout)
	if err != nil || status.WorkspaceSectionPresent || status.CrossReferences != LegacyCrossReferencesUnavailable {
		t.Fatalf("missing section stage: %+v %v", status, err)
	}
	if _, err := os.Stat(filepath.Join(checkout, "plugin-state")); !os.IsNotExist(err) {
		t.Fatalf("staging wrote plugin directory: %v", err)
	}
}
