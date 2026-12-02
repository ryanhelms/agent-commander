//go:build darwin || linux

package service

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"testing"

	"agentcommander.network/hostkit/privatestore"
)

func TestServiceCredentialStageRecoveryAfterRestart(t *testing.T) {
	if checkout := os.Getenv("COMMANDER_CREDENTIAL_RECOVERY_CHECKOUT"); checkout != "" {
		roots := func() ([]string, error) { return []string{checkout}, nil }
		store, err := privatestore.OpenInstanceStore(checkout, roots)
		if err != nil {
			t.Fatal(err)
		}
		defer store.Close()
		if os.Getenv("COMMANDER_CREDENTIAL_RECOVERY_STAGE") == "interrupt" {
			// This limit and signal disposition apply only to the child process.
			// The small journal intent fits; the >1 MiB record cannot be written.
			signal.Ignore(syscall.SIGXFSZ)
			if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &syscall.Rlimit{Cur: 4096, Max: 4096}); err != nil {
				t.Fatal(err)
			}
			if err := StageLegacyWorkerCredentials(store, checkout); !errors.Is(err, privatestore.ErrTransactionRecoveryRequired) {
				t.Fatalf("interrupted stage: %v", err)
			}
			pending, exists, err := store.Pending()
			if err != nil || !exists || pending.Record != credentialMigrationRecord {
				t.Fatalf("authenticated pending transaction: %t %v", exists, err)
			}
			return
		}
		pending, exists, err := store.Pending()
		if err != nil || !exists {
			t.Fatalf("pending transaction: %t %v", exists, err)
		}
		if err := RecoverLegacyWorkerCredentialStage(store, checkout, pending); err != nil {
			t.Fatal(err)
		}
		return
	}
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
	stateFile := filepath.Join(checkout, "state.json")
	tokens := make(map[string]string)
	receipts := make(map[string]map[string]string)
	for i := 0; i < 750; i++ {
		tokens[fmt.Sprintf("%064x", i)] = fmt.Sprintf("w-%032x", i)
	}
	for i := 0; i < 6500; i++ {
		receipts[fmt.Sprintf("%064x", i)] = map[string]string{"intent": fmt.Sprintf("%064x", i), "target": fmt.Sprintf("r-%032x", i)}
	}
	legacy, err := json.Marshal(map[string]any{"tokens": tokens, "receipts": receipts})
	if err != nil {
		t.Fatal(err)
	}
	if len(legacy) <= 1<<20 {
		t.Fatal("fixture did not exceed former migration limit")
	}
	if err := os.WriteFile(stateFile, legacy, 0600); err != nil {
		t.Fatal(err)
	}
	roots := func() ([]string, error) { return []string{checkout}, nil }
	registry, err := privatestore.OpenInstanceRegistry(roots)
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.Initialize(); err != nil {
		t.Fatal(err)
	}
	if err := registry.Close(); err != nil {
		t.Fatal(err)
	}
	store, err := privatestore.InitializeInstanceStore(checkout, roots)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	interrupted := exec.Command(os.Args[0], "-test.run=^TestServiceCredentialStageRecoveryAfterRestart$")
	interrupted.Env = append(os.Environ(), "COMMANDER_CREDENTIAL_RECOVERY_CHECKOUT="+checkout, "COMMANDER_CREDENTIAL_RECOVERY_STAGE=interrupt")
	interrupted.Stdin = bytes.NewReader(nil)
	var interruptionOutput bytes.Buffer
	interrupted.Stdout, interrupted.Stderr = &interruptionOutput, &interruptionOutput
	if err := interrupted.Run(); err != nil {
		t.Fatalf("interruption process failed: %v: %s", err, interruptionOutput.String())
	}
	store, err = privatestore.OpenInstanceStore(checkout, roots)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	pending, exists, err := store.Pending()
	if err != nil || !exists || pending.Record != credentialMigrationRecord {
		t.Fatalf("pending transaction: %t %v", exists, err)
	}
	if err := InspectLegacyWorkerCredentials(store, checkout); !errors.Is(err, privatestore.ErrTransactionRecoveryRequired) {
		t.Fatalf("pending transaction admitted inspection: %v", err)
	}
	wrong := pending
	wrong.Record = "different-feature"
	if err := RecoverLegacyWorkerCredentialStage(store, checkout, wrong); !errors.Is(err, privatestore.ErrTransactionIdentityMismatch) {
		t.Fatalf("different feature accepted: %v", err)
	}
	changed := bytes.Replace(legacy, []byte("w-00000000000000000000000000000000"), []byte("x-00000000000000000000000000000000"), 1)
	if bytes.Equal(changed, legacy) {
		t.Fatal("fixture mutation did not take effect")
	}
	if err := os.WriteFile(stateFile, changed, 0600); err != nil {
		t.Fatal(err)
	}
	if err := RecoverLegacyWorkerCredentialStage(store, checkout, pending); !errors.Is(err, privatestore.ErrTransactionConflict) {
		t.Fatalf("changed replacement accepted: %v", err)
	}
	if _, exists, err := store.Pending(); err != nil || !exists {
		t.Fatalf("failed recovery cleared intent: %t %v", exists, err)
	}
	if err := os.WriteFile(stateFile, legacy, 0600); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestServiceCredentialStageRecoveryAfterRestart$")
	cmd.Env = append(os.Environ(), "COMMANDER_CREDENTIAL_RECOVERY_CHECKOUT="+checkout)
	cmd.Stdin = bytes.NewReader(nil)
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	if err := cmd.Run(); err != nil {
		t.Fatalf("recovery process failed: %v: %s", err, output.String())
	}
	store, err = privatestore.OpenInstanceStore(checkout, roots)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := InspectLegacyWorkerCredentials(store, checkout); err != nil {
		t.Fatal(err)
	}
	if _, exists, err := store.Pending(); err != nil || exists {
		t.Fatalf("recovery left intent: %t %v", exists, err)
	}
}
