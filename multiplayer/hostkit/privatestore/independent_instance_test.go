//go:build darwin || linux

package privatestore

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestIndependentInstanceProcessLocks(t *testing.T) {
	if state := os.Getenv("COMMANDER_INDEPENDENT_INSTANCE_STATE"); state != "" {
		store, err := openInstanceStore(os.Getenv("COMMANDER_INDEPENDENT_INSTANCE_HOME"), state, noCheckouts)
		if err != nil {
			t.Fatal(err)
		}
		defer store.Close()
		if err := store.WriteAtomic("fixture", []byte("first")); err != nil {
			t.Fatal(err)
		}
		if _, err := fmt.Fprintln(os.Stdout, "ready"); err != nil {
			t.Fatal(err)
		}
		if _, err := bufio.NewReader(os.Stdin).ReadByte(); err != nil {
			t.Fatal(err)
		}
		return
	}
	home, first := instanceStoreFixture(t)
	second := filepath.Join(filepath.Dir(first), "second-state")
	if err := os.Mkdir(second, 0700); err != nil {
		t.Fatal(err)
	}
	for _, state := range []string{first, second} {
		store, err := initializeInstanceStore(home, state, noCheckouts, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := store.Close(); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestIndependentInstanceProcessLocks$")
	cmd.Env = append(os.Environ(), "COMMANDER_INDEPENDENT_INSTANCE_HOME="+home, "COMMANDER_INDEPENDENT_INSTANCE_STATE="+first)
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = in.Close(); _ = cmd.Process.Kill(); _ = cmd.Wait() })
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil || line != "ready\n" {
		t.Fatalf("child readiness failed: %v: %s", err, stderr.String())
	}
	other, err := openInstanceStore(home, second, noCheckouts)
	if err != nil {
		t.Fatalf("independent instance unavailable: %v", err)
	}
	defer other.Close()
	if err := other.WriteAtomic("fixture", []byte("second")); err != nil {
		t.Fatal(err)
	}
	if duplicate, err := openInstanceStore(home, first, noCheckouts); !errors.Is(err, ErrStoreBusy) {
		if duplicate != nil {
			duplicate.Close()
		}
		t.Fatalf("same instance was not busy: %v", err)
	}
	if _, err := in.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("child failed: %v: %s", err, stderr.String())
	}
}
