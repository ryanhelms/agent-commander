//go:build darwin || linux

package privatestore

import (
	"bytes"
	"os"
	"os/exec"
	"testing"
)

// This demonstrates the storage boundary, not an admission or authorization
// protocol. A caller must put the revocation and its receipt in the same
// record, serialize admissions separately, and replay unacknowledged requests.
func TestRevocationWitnessAcrossProcessExit(t *testing.T) {
	const initial = `{"active":true,"receipt":""}`
	const revoked = `{"active":false,"receipt":"revoke-1"}`
	const stageEnv = "COMMANDER_WITNESS_TEST_STAGE"
	if stage := os.Getenv(stageEnv); stage != "" {
		dir, err := openInstanceStore(os.Getenv("COMMANDER_WITNESS_TEST_HOME"), os.Getenv("COMMANDER_WITNESS_TEST_STATE"), noCheckouts)
		if err != nil {
			t.Fatal(err)
		}
		store, err := newInstanceStore(dir)
		if err != nil {
			t.Fatal(err)
		}
		err = store.UpdateAtomic("witness", 128, func(before []byte, exists bool) ([]byte, error) {
			if !exists || !bytes.Equal(before, []byte(initial)) {
				t.Fatal("unexpected starting state")
			}
			if stage == "before-intent" {
				os.Exit(21)
			}
			return []byte(revoked), nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if stage == "after-commit" {
			os.Exit(22)
		}
		t.Fatal("unknown stage")
	}

	for _, tc := range []struct {
		stage string
		code  int
		want  string
	}{
		{"before-intent", 21, initial},
		{"after-commit", 22, revoked},
	} {
		t.Run(tc.stage, func(t *testing.T) {
			home, state, store := transactionFixture(t)
			if err := store.UpdateAtomic("witness", 128, func([]byte, bool) ([]byte, error) { return []byte(initial), nil }); err != nil {
				t.Fatal(err)
			}
			if err := store.Close(); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(os.Args[0], "-test.run=^TestRevocationWitnessAcrossProcessExit$")
			cmd.Env = append(os.Environ(), stageEnv+"="+tc.stage, "COMMANDER_WITNESS_TEST_HOME="+home, "COMMANDER_WITNESS_TEST_STATE="+state)
			cmd.Stdin = bytes.NewReader(nil)
			var output bytes.Buffer
			cmd.Stdout = &output
			cmd.Stderr = &output
			err := cmd.Run()
			if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != tc.code {
				t.Fatalf("child exit: %v; output: %s", err, output.String())
			}
			dir, err := openInstanceStore(home, state, noCheckouts)
			if err != nil {
				t.Fatal(err)
			}
			reopened, err := newInstanceStore(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer reopened.Close()
			if _, pending, err := reopened.Pending(); err != nil || pending {
				t.Fatalf("unexpected pending intent: %t, %v", pending, err)
			}
			got, exists, err := reopened.ReadEntry("witness", 128)
			if err != nil || !exists || !bytes.Equal(got, []byte(tc.want)) {
				t.Fatalf("record = %q, exists = %t, err = %v; want %q", got, exists, err, tc.want)
			}
		})
	}
}
