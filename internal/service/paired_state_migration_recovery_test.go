//go:build darwin || linux

package service

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"agentcommander.network/hostkit/privatestore"
)

func TestLegacyStatePairRecoveryAfterRestart(t *testing.T) {
	if checkout := os.Getenv("COMMANDER_PAIR_RECOVERY_CHECKOUT"); checkout != "" {
		roots := func() ([]string, error) { return []string{checkout}, nil }
		store, err := privatestore.OpenInstanceStore(checkout, roots)
		if err != nil {
			t.Fatal(err)
		}
		defer store.Close()
		if os.Getenv("COMMANDER_PAIR_RECOVERY_STAGE") == "interrupt" {
			signal.Ignore(syscall.SIGXFSZ)
			if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &syscall.Rlimit{Cur: 4096, Max: 4096}); err != nil {
				t.Fatal(err)
			}
			if _, err := StageLegacyServiceWorkspaceState(store, checkout); !errors.Is(err, privatestore.ErrTransactionRecoveryRequired) {
				t.Fatalf("interrupted stage: %v", err)
			}
			return
		}
		pending, exists, err := store.Pending()
		if err != nil || !exists {
			t.Fatalf("pending: %t %v", exists, err)
		}
		if _, err := RecoverLegacyServiceWorkspaceStateStage(store, checkout, pending); err != nil {
			t.Fatal(err)
		}
		return
	}
	for _, written := range []bool{false, true} {
		name := "before_record"
		if written {
			name = "after_record"
		}
		t.Run(name, func(t *testing.T) { testLegacyStatePairRecovery(t, written) })
	}
}

func testLegacyStatePairRecovery(t *testing.T, written bool) {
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
	core := []byte(`{"runs":[],"opaque":"` + strings.Repeat("x", 10000) + `"}`)
	section := []byte(pairedTestSection)
	corePath := filepath.Join(checkout, "state.json")
	sectionPath := filepath.Join(checkout, "plugin-state", "commander.workspaces", workspaceSectionID+".json")
	if err := os.WriteFile(corePath, core, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sectionPath, section, 0600); err != nil {
		t.Fatal(err)
	}
	store := newServiceStateStageTestStore(t, checkout)
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	runChild := func(interrupt bool) {
		cmd := exec.Command(os.Args[0], "-test.run=^TestLegacyStatePairRecoveryAfterRestart$")
		cmd.Env = append(os.Environ(), "COMMANDER_PAIR_RECOVERY_CHECKOUT="+checkout)
		if interrupt {
			cmd.Env = append(cmd.Env, "COMMANDER_PAIR_RECOVERY_STAGE=interrupt")
		}
		cmd.Stdin = bytes.NewReader(nil)
		var output bytes.Buffer
		cmd.Stdout, cmd.Stderr = &output, &output
		if err := cmd.Run(); err != nil {
			t.Fatalf("recovery subprocess: %v: %s", err, output.String())
		}
	}
	runChild(true)
	roots := func() ([]string, error) { return []string{checkout}, nil }
	store, err = privatestore.OpenInstanceStore(checkout, roots)
	if err != nil {
		t.Fatal(err)
	}
	pending, exists, err := store.Pending()
	if err != nil || !exists || pending.Record != pairedStateMigrationRecord {
		t.Fatalf("pending: %t %v", exists, err)
	}
	wrong := pending
	wrong.OperationID = strings.Repeat("0", len(pending.OperationID))
	if wrong.OperationID == pending.OperationID {
		wrong.OperationID = strings.Repeat("1", len(pending.OperationID))
	}
	if _, err := RecoverLegacyServiceWorkspaceStateStage(store, checkout, wrong); !errors.Is(err, privatestore.ErrTransactionIdentityMismatch) {
		t.Fatalf("wrong operation: %v", err)
	}
	other := pending
	other.Record = "another-feature"
	if _, err := RecoverLegacyServiceWorkspaceStateStage(store, checkout, other); !errors.Is(err, privatestore.ErrTransactionIdentityMismatch) {
		t.Fatalf("wrong record: %v", err)
	}
	if written {
		frame, err := encodeLegacyStatePair(core, section, true)
		if err != nil {
			t.Fatal(err)
		}
		stageFile := filepath.Join(home, ".agent-commander", "security", "instances", pending.InstanceID, pairedStateMigrationRecord)
		if err := os.WriteFile(stageFile, frame, 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, file := range []struct {
		path    string
		content []byte
	}{{corePath, core}, {sectionPath, section}} {
		changed := append(bytes.Clone(file.content), ' ')
		if err := os.WriteFile(file.path, changed, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := RecoverLegacyServiceWorkspaceStateStage(store, checkout, pending); !errors.Is(err, privatestore.ErrTransactionConflict) {
			t.Fatalf("changed source accepted: %v", err)
		}
		if _, exists, err := store.Pending(); err != nil || !exists {
			t.Fatalf("changed source cleared intent: %t %v", exists, err)
		}
		if err := os.WriteFile(file.path, file.content, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	runChild(false)
	store, err = privatestore.OpenInstanceStore(checkout, roots)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	status, err := InspectLegacyServiceWorkspaceState(store, checkout)
	if err != nil || !status.WorkspaceSectionPresent || status.CrossReferences != LegacyCrossReferencesInconsistent {
		t.Fatalf("recovered stage: %+v %v", status, err)
	}
	if _, err := RecoverLegacyServiceWorkspaceStateStage(store, checkout, pending); !errors.Is(err, privatestore.ErrTransactionRecoveryRequired) {
		t.Fatalf("missing intent: %v", err)
	}
}
