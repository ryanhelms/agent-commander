//go:build darwin || linux

package privatestore

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
)

func instanceStoreFixture(t *testing.T) (string, string) {
	t.Helper()
	home, state, r := registryFixture(t)
	if err := r.Initialize(); err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	return home, state
}

func TestInstanceStoreLifecycleAndLocks(t *testing.T) {
	home, state := instanceStoreFixture(t)
	dir, err := initializeInstanceStore(home, state, noCheckouts, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := dir.WriteAtomic("policy", []byte("one")); err != nil {
		t.Fatal(err)
	}
	if err := dir.WriteAtomic("INSTANCE.MARKER", []byte("bad")); err == nil {
		t.Fatal("overwrote reserved marker")
	}
	if duplicate, err := initializeInstanceStore(home, state, noCheckouts, nil); !errors.Is(err, ErrInstanceStoreInitialized) {
		if duplicate != nil {
			duplicate.Close()
		}
		t.Fatalf("duplicate initialization: %v", err)
	}
	if other, err := openInstanceStore(home, state, noCheckouts); !errors.Is(err, ErrStoreBusy) {
		if other != nil {
			other.Close()
		}
		t.Fatalf("lock contention: %v", err)
	}
	if err := dir.Close(); err != nil {
		t.Fatal(err)
	}
	alias := state + "-alias"
	if err := os.Symlink(state, alias); err != nil {
		t.Fatal(err)
	}
	dir, err = openInstanceStore(home, alias, noCheckouts)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	if data, err := dir.Read("policy", 10); err != nil || string(data) != "one" {
		t.Fatalf("reopened %q: %v", data, err)
	}
}

func TestInstanceStoreMissingOrMismatchedMarker(t *testing.T) {
	for _, corrupt := range []bool{false, true} {
		t.Run(map[bool]string{false: "missing", true: "mismatched"}[corrupt], func(t *testing.T) {
			home, state := instanceStoreFixture(t)
			dir, err := initializeInstanceStore(home, state, noCheckouts, nil)
			if err != nil {
				t.Fatal(err)
			}
			if err := dir.Close(); err != nil {
				t.Fatal(err)
			}
			_, record, err := getInstanceStoreRecord(home, state, noCheckouts)
			if err != nil {
				t.Fatal(err)
			}
			marker := filepath.Join(home, ".agent-commander", "security", "instances", record.ID, instanceMarker)
			if corrupt {
				err = os.WriteFile(marker, []byte("wrong"), 0600)
			} else {
				err = os.Remove(marker)
			}
			if err != nil {
				t.Fatal(err)
			}
			if dir, err := openInstanceStore(home, state, noCheckouts); !errors.Is(err, ErrInstanceStoreRecoveryRequired) {
				if dir != nil {
					dir.Close()
				}
				t.Fatalf("marker accepted: %v", err)
			}
		})
	}
}

func TestInstanceStoreCrashPointsRequireExplicitRecovery(t *testing.T) {
	for _, stage := range []string{"pending", "directory", "marker", "active"} {
		t.Run(stage, func(t *testing.T) {
			home, state := instanceStoreFixture(t)
			crash := errors.New("simulated crash")
			if dir, err := initializeInstanceStore(home, state, noCheckouts, func(at string) error {
				if at == stage {
					return crash
				}
				return nil
			}); !errors.Is(err, crash) {
				if dir != nil {
					dir.Close()
				}
				t.Fatalf("crash injection: %v", err)
			}
			dir, err := openInstanceStore(home, state, noCheckouts)
			if stage == "active" {
				if err != nil {
					t.Fatal(err)
				}
				dir.Close()
				return
			}
			if !errors.Is(err, ErrInstanceStoreRecoveryRequired) {
				if dir != nil {
					dir.Close()
				}
				t.Fatalf("pending open: %v", err)
			}
			if dir, err := initializeInstanceStore(home, state, noCheckouts, nil); !errors.Is(err, ErrInstanceStoreRecoveryRequired) {
				if dir != nil {
					dir.Close()
				}
				t.Fatalf("pending reinitialize: %v", err)
			}
			dir, err = recoverInstanceStore(home, state, noCheckouts)
			if err != nil {
				t.Fatal(err)
			}
			dir.Close()
		})
	}
}

func TestPendingRecoveryPreservesExistingRecords(t *testing.T) {
	home, state := instanceStoreFixture(t)
	crash := errors.New("simulated crash")
	if _, err := initializeInstanceStore(home, state, noCheckouts, func(stage string) error {
		if stage == "directory" {
			return crash
		}
		return nil
	}); !errors.Is(err, crash) {
		t.Fatal(err)
	}
	_, record, err := getInstanceStoreRecord(home, state, noCheckouts)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, ".agent-commander", "security", "instances", record.ID, "policy")
	if err := os.WriteFile(path, []byte("do not replace"), 0600); err != nil {
		t.Fatal(err)
	}
	if dir, err := recoverInstanceStore(home, state, noCheckouts); !errors.Is(err, ErrInstanceStoreRecoveryRequired) {
		if dir != nil {
			dir.Close()
		}
		t.Fatalf("recovery accepted record: %v", err)
	}
	if raw, err := os.ReadFile(path); err != nil || string(raw) != "do not replace" {
		t.Fatalf("record changed %q: %v", raw, err)
	}
}

func TestInstanceStoreRejectsStateDirectoryReplacement(t *testing.T) {
	home, state := instanceStoreFixture(t)
	dir, err := initializeInstanceStore(home, state, noCheckouts, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	if err := os.Rename(state, state+"-old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(state, 0700); err != nil {
		t.Fatal(err)
	}
	if err := dir.WriteAtomic("policy", []byte("bad")); !errors.Is(err, ErrInstanceReplaced) {
		t.Fatalf("accepted replaced state: %v", err)
	}
}

func TestInstanceStoreRegistryLockAndMissingStore(t *testing.T) {
	home, state, r := registryFixture(t)
	if err := r.Initialize(); err != nil {
		t.Fatal(err)
	}
	if _, err := initializeInstanceStore(home, state, noCheckouts, nil); !errors.Is(err, ErrStoreBusy) {
		t.Fatalf("registry contention: %v", err)
	}
	if _, err := r.Enroll(state); err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := openInstanceStore(home, state, noCheckouts); !errors.Is(err, ErrInstanceStoreUninitialized) {
		t.Fatalf("opened uninitialized store: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, ".agent-commander", "security", "instances")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("open created instance directory: %v", err)
	}
}

func TestInstanceStoreProcessInitialization(t *testing.T) {
	if mode := os.Getenv("COMMANDER_INSTANCE_PROCESS_MODE"); mode != "" {
		home, state := os.Getenv("COMMANDER_INSTANCE_HOME"), os.Getenv("COMMANDER_INSTANCE_STATE")
		if mode == "interrupt" {
			_, err := initializeInstanceStore(home, state, noCheckouts, func(at string) error {
				if at == "marker" {
					os.Exit(0)
				}
				return nil
			})
			t.Fatalf("interruption not reached: %v", err)
		}
		var dir *Directory
		var err error
		if mode == "recover" {
			dir, err = recoverInstanceStore(home, state, noCheckouts)
		} else {
			dir, err = initializeInstanceStore(home, state, noCheckouts, nil)
		}
		if err == nil {
			dir.Close()
			os.Exit(0)
		}
		if errors.Is(err, ErrStoreBusy) || errors.Is(err, ErrInstanceStoreInitialized) || errors.Is(err, ErrInstanceStoreRecoveryRequired) {
			os.Exit(3)
		}
		t.Fatal(err)
	}
	t.Run("interrupted", func(t *testing.T) {
		home, state := instanceStoreFixture(t)
		cmd := exec.Command(os.Args[0], "-test.run=^TestInstanceStoreProcessInitialization$")
		cmd.Env = append(os.Environ(), "COMMANDER_INSTANCE_PROCESS_MODE=interrupt", "COMMANDER_INSTANCE_HOME="+home, "COMMANDER_INSTANCE_STATE="+state)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("child: %v: %s", err, out)
		}
		dir, err := recoverInstanceStore(home, state, noCheckouts)
		if err != nil {
			t.Fatal(err)
		}
		dir.Close()
	})
	for _, mode := range []string{"initialize", "recover"} {
		t.Run("concurrent-"+mode, func(t *testing.T) {
			home, state := instanceStoreFixture(t)
			if mode == "recover" {
				interrupted := errors.New("stop")
				if _, err := initializeInstanceStore(home, state, noCheckouts, func(at string) error {
					if at == "marker" {
						return interrupted
					}
					return nil
				}); !errors.Is(err, interrupted) {
					t.Fatal(err)
				}
			}
			start := make(chan struct{})
			results := make(chan int, 2)
			var wg sync.WaitGroup
			for i := 0; i < 2; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					<-start
					cmd := exec.Command(os.Args[0], "-test.run=^TestInstanceStoreProcessInitialization$")
					cmd.Env = append(os.Environ(), "COMMANDER_INSTANCE_PROCESS_MODE="+mode, "COMMANDER_INSTANCE_HOME="+home, "COMMANDER_INSTANCE_STATE="+state)
					if err := cmd.Run(); err == nil {
						results <- 0
					} else if exit, ok := err.(*exec.ExitError); ok {
						results <- exit.ExitCode()
					} else {
						results <- -1
					}
				}()
			}
			close(start)
			wg.Wait()
			close(results)
			ok, refused := 0, 0
			for code := range results {
				if code == 0 {
					ok++
				} else if code == 3 {
					refused++
				} else {
					t.Fatalf("unexpected child status %d", code)
				}
			}
			if ok != 1 || refused != 1 {
				t.Fatalf("concurrent results: %d initialized, %d refused", ok, refused)
			}
		})
	}
}
