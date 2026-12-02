package harness

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"agentcommander/internal/catalog"
)

const (
	fixtureEntryURL     = "https://fixture.example.test/harnesses.json"
	fixtureSignatureURL = "https://fixture.example.test/harnesses.sig"
)

type signedCatalogFixture struct {
	state     string
	private   ed25519.PrivateKey
	publicPEM []byte
}

func newSignedCatalogFixture(t *testing.T) signedCatalogFixture {
	t.Helper()
	pub, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	f := signedCatalogFixture{t.TempDir(), private, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})}
	if err := SetSignedCatalogSource(t.Context(), f.state, fixtureEntryURL, fixtureSignatureURL, f.publicPEM); err != nil {
		t.Fatal(err)
	}
	return f
}

func signedFixtureEntry(id string) Entry {
	return Entry{ID: id, Name: id, Kind: "agent", Group: "open_source", Binaries: []string{id}}
}

func (f signedCatalogFixture) proof(t *testing.T, revision uint64, entries ...Entry) catalog.BinaryProof {
	t.Helper()
	if entries == nil {
		entries = []Entry{}
	}
	raw, err := json.Marshal(signedCatalogFile{Version: 1, Revision: revision, Harnesses: entries})
	if err != nil {
		t.Fatal(err)
	}
	return catalog.BinaryProof{Manifest: raw, Signature: ed25519.Sign(f.private, raw)}
}

func fixtureFetch(proof catalog.BinaryProof) func(context.Context, string, string, int64) (catalog.BinaryProof, error) {
	return func(_ context.Context, entry, signature string, limit int64) (catalog.BinaryProof, error) {
		if entry != fixtureEntryURL || signature != fixtureSignatureURL || limit != maxSignedCatalog {
			return catalog.BinaryProof{}, errors.New("refresh did not use pinned endpoints and size limit")
		}
		return proof, nil
	}
}

func (f signedCatalogFixture) retain(t *testing.T, proof catalog.BinaryProof) SignedCatalogReceipt {
	t.Helper()
	receipt, err := refreshSignedCatalog(t.Context(), f.state, fixtureFetch(proof))
	if err != nil {
		t.Fatal(err)
	}
	return receipt
}

func TestSignedCatalogPreservesExactBytesAndRejectsInvalidRefreshes(t *testing.T) {
	f := newSignedCatalogFixture(t)
	proof := f.proof(t, 2, signedFixtureEntry("fixture"))
	proof.Manifest = append(proof.Manifest, '\n')
	proof.Signature = ed25519.Sign(f.private, proof.Manifest)
	want := f.retain(t, proof)
	sourcePath, proofPath, _ := signedCatalogPaths(f.state)
	for _, path := range []string{sourcePath, proofPath} {
		stat, err := os.Stat(path)
		if err != nil || stat.Mode().Perm() != 0600 {
			t.Fatalf("expected owner-private state at %s: %v", filepath.Base(path), err)
		}
	}
	saved, err := os.ReadFile(proofPath)
	if err != nil {
		t.Fatal(err)
	}
	onDisk, err := readCatalogProof(proofPath)
	if err != nil || !bytes.Equal(onDisk.Catalog, proof.Manifest) || !bytes.Equal(onDisk.Signature, proof.Signature) {
		t.Fatalf("proof bytes changed in persistence: %v", err)
	}
	before, err := os.Stat(proofPath)
	if err != nil {
		t.Fatal(err)
	}
	if repeated := f.retain(t, proof); repeated != want {
		t.Fatalf("idempotent refresh returned %+v, want %+v", repeated, want)
	}
	after, err := os.Stat(proofPath)
	if err != nil || !os.SameFile(before, after) {
		t.Fatalf("idempotent refresh rewrote the verified snapshot: %v", err)
	}
	other := newSignedCatalogFixture(t)
	changedBytes := proof
	changedBytes.Manifest = bytes.TrimSpace(proof.Manifest)
	for label, candidate := range map[string]catalog.BinaryProof{
		"rollback":            f.proof(t, 1, signedFixtureEntry("fixture")),
		"revision reuse":      f.proof(t, 2, signedFixtureEntry("fixture")),
		"wrong publisher":     other.proof(t, 3, signedFixtureEntry("fixture")),
		"changed bytes":       changedBytes,
		"truncated signature": {Manifest: proof.Manifest, Signature: proof.Signature[:63]},
		"invalid manifest":    f.proof(t, 3, signedFixtureEntry("fixture"), signedFixtureEntry("fixture")),
	} {
		t.Run(label, func(t *testing.T) {
			if _, err := refreshSignedCatalog(t.Context(), f.state, fixtureFetch(candidate)); err == nil {
				t.Fatal("invalid refresh succeeded")
			}
			data, err := os.ReadFile(proofPath)
			if err != nil || !bytes.Equal(saved, data) {
				t.Fatalf("invalid refresh replaced retained proof: %v", err)
			}
		})
	}
	if err := SetSignedCatalogSource(t.Context(), f.state, fixtureEntryURL, fixtureSignatureURL, other.publicPEM); err == nil {
		t.Fatal("different key replaced the publisher pin")
	}
	if got := f.retain(t, f.proof(t, 3, signedFixtureEntry("new"))); got.Revision != 3 {
		t.Fatalf("new revision returned %+v", got)
	}
}

func TestSignedCatalogConcurrentRefreshKeepsNewerRevision(t *testing.T) {
	f := newSignedCatalogFixture(t)
	old, latest := f.proof(t, 1), f.proof(t, 2, signedFixtureEntry("latest"))
	started := make(chan struct{})
	release := make(chan struct{})
	result := make(chan error, 1)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	go func() {
		_, err := refreshSignedCatalog(ctx, f.state, func(ctx context.Context, _, _ string, _ int64) (catalog.BinaryProof, error) {
			close(started)
			select {
			case <-release:
				return old, nil
			case <-ctx.Done():
				return catalog.BinaryProof{}, ctx.Err()
			}
		})
		result <- err
	}()
	receiveMonitorValue(t, started)
	f.retain(t, latest)
	close(release)
	if err := receiveMonitorValue(t, result); err == nil || !strings.Contains(err.Error(), "roll back") {
		t.Fatalf("late refresh returned %v", err)
	}
}

func TestSignedCatalogStrictValidation(t *testing.T) {
	good := `{"version":1,"revision":9,"harnesses":[{"id":"fixture","name":"Fixture","kind":"agent","group":"vendor","binaries":["fixture"],"login":[]}]}`
	shell := strings.Replace(good, `"login":[]`, `"install_script":"fixture | sh","login":[]`, 1)
	for _, raw := range []string{good, shell} {
		file, err := decodeSignedCatalog([]byte(raw))
		if err != nil || file.Harnesses[0].Login == nil {
			t.Fatalf("valid entry lost empty login argv or was rejected: %v", err)
		}
	}
	entries, err := Catalog()
	if err != nil {
		t.Fatal(err)
	}
	f := newSignedCatalogFixture(t)
	f.retain(t, f.proof(t, 1, entries...))
	for label, raw := range map[string]string{
		"duplicate key":              strings.Replace(good, `"revision":9`, `"revision":1,"revision":9`, 1),
		"duplicate nested key":       strings.Replace(good, `"login":[]`, `"status":{"args":["status"],"parse":"exit","parse":"json"}`, 1),
		"case alias":                 strings.Replace(good, `"revision"`, `"Revision"`, 1),
		"unknown entry field":        strings.Replace(good, `"login":[]`, `"contribution":{},"login":[]`, 1),
		"trailing JSON":              good + "{}",
		"missing list":               `{"version":1,"revision":1,"harnesses":null}`,
		"zero revision":              strings.Replace(good, `"revision":9`, `"revision":0`, 1),
		"path traversal":             strings.Replace(good, `"binaries":["fixture"]`, `"binaries":["../fixture"]`, 1),
		"invalid profile":            strings.Replace(good, `"login":[]`, `"profile":{"env":"PROFILE","home_env":"HOME","watch":["../outside"]}`, 1),
		"unrecognized managed entry": strings.Replace(good, `"login":[]`, `"managed":true`, 1),
		"two installers":             strings.Replace(shell, `"login":[]`, `"install":["fixture"],"login":[]`, 1),
		"bad website":                strings.Replace(good, `"login":[]`, `"website":"javascript:alert(1)"`, 1),
	} {
		t.Run(label, func(t *testing.T) {
			if _, err := decodeSignedCatalog([]byte(raw)); err == nil {
				t.Fatal("malformed document was accepted")
			}
		})
	}
}

func TestMonitorSignedCatalogRetainsTrustedEntriesAndFollowsRefresh(t *testing.T) {
	f := newSignedCatalogFixture(t)
	f.state = t.TempDir() // Start observing before the first source pin exists.
	env := newFixture(t).env
	m, err := NewMonitor(f.state, env)
	if err != nil {
		t.Fatal(err)
	}
	watcher := newFixtureStatusWatcher()
	m.newWatcher = func() (statusChangeWatcher, error) { return watcher, nil }
	t.Cleanup(m.Close)
	first, changes := monitorSubscription(t, m)
	builtin, err := Catalog()
	if err != nil || len(first) != len(builtin) {
		t.Fatalf("expected builtins before the first pin: %d statuses, %v", len(first), err)
	}
	if watched := receiveMonitorValue(t, watcher.paths); !slices.Contains(watched, f.state) {
		t.Fatalf("watch omitted the parent for a missing catalog directory: %v", watched)
	}
	if err := SetSignedCatalogSource(t.Context(), f.state, fixtureEntryURL, fixtureSignatureURL, f.publicPEM); err != nil {
		t.Fatal(err)
	}
	wakeMonitor(watcher.changes)
	entry := signedFixtureEntry("fixture")
	watched := receiveMonitorValue(t, watcher.paths)
	if !slices.Contains(watched, filepath.Join(f.state, "catalog")) {
		t.Fatalf("watch omitted the proof directory: %v", watched)
	}
	f.retain(t, f.proof(t, 1, entry))
	wakeMonitor(watcher.changes)
	expectCatalogFrame(t, changes, "fixture", "fixture")

	_, proofPath, _ := signedCatalogPaths(f.state)
	if err := writeAtomic(t.Context(), proofPath, []byte(`{"catalog":"Zm9yZ2Vk"}`)); err != nil {
		t.Fatal(err)
	}
	list, err := m.List(t.Context())
	if err != nil || len(list) != 1 || list[0].ID != entry.ID {
		t.Fatalf("invalid disk proof replaced the last trusted entry: %+v, %v", list, err)
	}
	restarted, err := NewMonitor(f.state, env)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	if !reflect.DeepEqual(restarted.all(), builtin) {
		t.Fatal("monitor with an invalid startup proof did not fall back to builtins")
	}
}

func expectCatalogFrame(t *testing.T, changes <-chan []Status, id, name string) {
	t.Helper()
	timeout := time.NewTimer(5 * time.Second)
	defer timeout.Stop()
	for {
		select {
		case frame := <-changes:
			if len(frame) == 1 && frame[0].ID == id && frame[0].Name == name {
				return
			}
		case <-timeout.C:
			t.Fatalf("monitor did not emit the refreshed status for %s", id)
		}
	}
}

func TestMonitorSignedCatalogCancelsAStaleProbeBeforeItsNextCommand(t *testing.T) {
	f := newSignedCatalogFixture(t)
	host := newFixture(t)
	host.install(t, "fixture")
	host.install(t, "replacement")
	old := signedFixtureEntry("fixture")
	old.VersionArgs = []string{"--version"}
	old.Verified = true
	old.Status = &Probe{Args: []string{"old-status"}, Parse: "exit"}
	f.retain(t, f.proof(t, 1, old))
	started := make(chan struct{})
	release := make(chan struct{})
	var oldStatusCalls atomic.Int32
	host.env.Run = func(ctx context.Context, _ string, _ []string, argv ...string) ([]byte, int, error) {
		switch argv[1] {
		case "--version":
			close(started)
			<-release
			return []byte("1.2.3"), 0, nil
		case "old-status":
			oldStatusCalls.Add(1)
		}
		return nil, 0, nil
	}
	m, err := NewMonitor(f.state, host.env)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	type outcome struct {
		Status
		err error
	}
	result := make(chan outcome, 1)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	go func() {
		status, err := m.Check(ctx, old.ID)
		result <- outcome{status, err}
	}()
	receiveMonitorValue(t, started)
	next := signedFixtureEntry(old.ID)
	next.Name = "Replacement"
	next.Binaries = []string{"replacement"}
	f.retain(t, f.proof(t, 2, next))
	close(release)
	got := receiveMonitorValue(t, result)
	if got.err != nil || got.Name != next.Name || filepath.Base(got.Executable) != "replacement" || got.Version != "" {
		t.Fatalf("stale result survived refresh: %+v", got)
	}
	if oldStatusCalls.Load() != 0 {
		t.Fatal("withdrawn probe dispatched its next command")
	}
}

func TestMonitorSignedCatalogRejectsADeferredActionAfterReplacement(t *testing.T) {
	for _, purpose := range []string{"login", "install"} {
		t.Run(purpose, func(t *testing.T) {
			f := newSignedCatalogFixture(t)
			host := newFixture(t)
			host.install(t, "installed-fixture")
			old := signedFixtureEntry("fixture")
			if purpose == "login" {
				old.Binaries = []string{"installed-fixture"}
				old.Login = []string{"old-login"}
			} else {
				old.Install = []string{"installed-fixture", "old-install"}
			}
			f.retain(t, f.proof(t, 1, old))
			m, err := NewMonitor(f.state, host.env)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(m.Close)
			calls := filepath.Join(t.TempDir(), "tmux-calls")
			tmux := filepath.Join(t.TempDir(), "tmux-fixture")
			script := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> \"$FIXTURE_TMUX_CALLS\"\nexit 1\n"
			t.Setenv("FIXTURE_TMUX_CALLS", calls)
			if err := os.WriteFile(tmux, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			started, release := make(chan struct{}), make(chan struct{})
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			m.sessions.tmux = func() (string, error) {
				close(started)
				select {
				case <-release:
					return tmux, nil
				case <-ctx.Done():
					return "", ctx.Err()
				}
			}
			result := make(chan error, 1)
			go func() {
				start := m.Login
				if purpose == "install" {
					start = m.Install
				}
				_, err := start(ctx, old.ID)
				result <- err
			}()
			receiveMonitorValue(t, started)
			replacement := old
			replacement.Name = "Replacement"
			replacement.Login = []string{"new-login"}
			replacement.Install = nil
			f.retain(t, f.proof(t, 2, replacement))
			close(release)
			if err := receiveMonitorValue(t, result); !errors.Is(err, ErrNoCommand) || !strings.Contains(err.Error(), "changed before dispatch") {
				t.Fatalf("stale %s returned %v", purpose, err)
			}
			raw, err := os.ReadFile(calls)
			if err != nil || !bytes.Contains(raw, []byte("has-session")) || bytes.Contains(raw, []byte("new-session")) {
				t.Fatalf("unexpected tmux dispatch: %q, %v", raw, err)
			}
		})
	}
}

func TestSignedCatalogProofRecoveryPreservesRevisionFloor(t *testing.T) {
	f := newSignedCatalogFixture(t)
	entry := signedFixtureEntry("fixture")
	original := f.proof(t, 5, entry)
	want := f.retain(t, original)
	_, path, _ := signedCatalogPaths(f.state)
	for _, damage := range []string{"corrupt", "missing"} {
		t.Run(damage, func(t *testing.T) {
			var err error
			if damage == "corrupt" {
				err = os.WriteFile(path, []byte("damaged"), 0600)
			} else {
				err = os.Remove(path)
			}
			if err != nil {
				t.Fatal(err)
			}
			for _, proof := range []catalog.BinaryProof{f.proof(t, 4, entry), f.proof(t, 5)} {
				if _, err := refreshSignedCatalog(t.Context(), f.state, fixtureFetch(proof)); err == nil {
					t.Fatal("damaged proof allowed rollback or revision reuse")
				}
			}
			if got := f.retain(t, original); got != want {
				t.Fatalf("recovered receipt = %+v, want %+v", got, want)
			}
		})
	}
}

func TestSignedCatalogRejectsUnsafeTrustPaths(t *testing.T) {
	for _, name := range []string{"state alias", "writable ancestor", "writable catalog", "lock alias", "lock writable", "pin writable", "snapshot alias", "snapshot writable"} {
		t.Run(name, func(t *testing.T) {
			f := newSignedCatalogFixture(t)
			source, proof, lock := signedCatalogPaths(f.state)
			want := f.proof(t, 1)
			f.retain(t, want)
			symlink := func(path string) {
				t.Helper()
				if err := os.Rename(path, path+".target"); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(path+".target", path); err != nil {
					t.Fatal(err)
				}
			}
			writable := func(path string) {
				t.Helper()
				if err := os.Chmod(path, 0770); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(path, 0700) })
			}
			switch name {
			case "state alias":
				link := filepath.Join(t.TempDir(), "state")
				if err := os.Symlink(f.state, link); err != nil {
					t.Fatal(err)
				}
				f.state = link
			case "writable ancestor":
				parent := t.TempDir()
				writable(parent)
				moved := filepath.Join(parent, "state")
				if err := os.Rename(f.state, moved); err != nil {
					t.Fatal(err)
				}
				f.state = moved
			case "writable catalog":
				writable(filepath.Dir(source))
			case "lock alias":
				symlink(lock)
			case "lock writable":
				writable(lock)
			case "pin writable":
				writable(source)
			case "snapshot alias":
				symlink(proof)
			case "snapshot writable":
				writable(proof)
			}
			if _, err := refreshSignedCatalog(t.Context(), f.state, fixtureFetch(want)); err == nil {
				t.Fatal("unsafe trust state was accepted during refresh")
			}
			m, err := NewMonitor(f.state, newFixture(t).env)
			if err != nil {
				t.Fatal(err)
			}
			defer m.Close()
			// The read side checks trust paths even without acquiring the lock.
			if m.catalogReceipt.Revision != 0 {
				t.Fatal("unsafe trust state was loaded by monitor")
			}
		})
	}
}

func TestSignedCatalogManagedEntriesPreserveNativeIdentity(t *testing.T) {
	builtin := entry(t, "codex")
	f := newSignedCatalogFixture(t)
	builtin.Name = "New display name"
	f.retain(t, f.proof(t, 1, builtin))
	for _, mutate := range []func(*Entry){
		func(e *Entry) { e.Managed = false },
		func(e *Entry) { e.Binaries = []string{"other"} },
		func(e *Entry) { e.Login = []string{"other"} },
		func(e *Entry) { e.Status = &Probe{Args: []string{"other"}, Parse: "exit"} },
		func(e *Entry) { e.Profile = &Profile{Env: "AGENT_COMMANDER_CODEX_PROFILE", HomeEnv: "PATH"} },
		func(e *Entry) { e.ID = "other"; e.Managed = false },
	} {
		entry := builtin
		mutate(&entry)
		if _, err := refreshSignedCatalog(t.Context(), f.state, fixtureFetch(f.proof(t, 2, entry))); err == nil {
			t.Fatalf("invalid managed identity was accepted: %+v", entry)
		}
	}
	raw := []byte(`{"verſion":1,"revision":1,"harnesses":[]}`)
	if _, err := decodeSignedCatalog(raw); err == nil {
		t.Fatal("Unicode case-fold schema alias was accepted")
	}
}

func TestMonitorSignedCatalogFirstPinSharesDispatchLock(t *testing.T) {
	state := t.TempDir()
	keys := newSignedCatalogFixture(t)
	m, err := NewMonitor(state, newFixture(t).env)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	unlock, err := m.lockCatalogDispatch(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	err = SetSignedCatalogSource(ctx, state, fixtureEntryURL, fixtureSignatureURL, keys.publicPEM)
	unlock()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("first publisher pin bypassed dispatch lock: %v", err)
	}
	if err := SetSignedCatalogSource(t.Context(), state, fixtureEntryURL, fixtureSignatureURL, keys.publicPEM); err != nil {
		t.Fatal(err)
	}
}

func TestMonitorSignedCatalogFencesNativeChildStart(t *testing.T) {
	f := newSignedCatalogFixture(t)
	host := newFixture(t)
	host.install(t, "fixture")
	executable := host.env.lookPath("fixture")
	marker := filepath.Join(t.TempDir(), "started")
	if err := os.WriteFile(executable, []byte("#!/bin/sh\n: > \"$1\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	old := signedFixtureEntry("fixture")
	old.VersionArgs = []string{marker}
	f.retain(t, f.proof(t, 1, old))
	ready, start := make(chan struct{}), make(chan struct{})
	host.env.Run = func(ctx context.Context, dir string, vars []string, argv ...string) ([]byte, int, error) {
		close(ready)
		select {
		case <-start:
			return runCommand(ctx, dir, vars, argv...)
		case <-ctx.Done():
			return nil, -1, ctx.Err()
		}
	}
	m, err := NewMonitor(f.state, host.env)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	result := make(chan error, 1)
	go func() {
		_, err := m.Check(ctx, old.ID)
		result <- err
	}()
	receiveMonitorValue(t, ready)
	replacement := old
	replacement.VersionArgs = nil
	f.retain(t, f.proof(t, 2, replacement))
	close(start)
	if err := receiveMonitorValue(t, result); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("old child ran after commit: %v", err)
	}
}

func TestMonitorSignedCatalogWriterRunsWhileProbeChildIsAlive(t *testing.T) {
	f := newSignedCatalogFixture(t)
	host := newFixture(t)
	host.install(t, "fixture")
	executable := host.env.lookPath("fixture")
	dir := t.TempDir()
	started, release := filepath.Join(dir, "started"), filepath.Join(dir, "release")
	script := "#!/bin/sh\n: > \"$1\"\nwhile [ ! -f \"$2\" ]; do /bin/sleep .02; done\n"
	if err := os.WriteFile(executable, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	old := signedFixtureEntry("fixture")
	old.VersionArgs = []string{started, release}
	f.retain(t, f.proof(t, 1, old))
	host.env.Run = runCommand
	host.env.Timeout = 5 * time.Second
	m, err := NewMonitor(f.state, host.env)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	result := make(chan error, 1)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	go func() {
		_, err := m.Check(ctx, old.ID)
		result <- err
	}()
	for {
		if _, err := os.Stat(started); err == nil {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("probe child never started")
		case <-time.After(10 * time.Millisecond):
		}
	}
	replacement := old
	replacement.VersionArgs = nil
	next := f.proof(t, 2, replacement)
	writeCtx, stop := context.WithTimeout(t.Context(), time.Second)
	defer stop()
	if _, err := refreshSignedCatalog(writeCtx, f.state, fixtureFetch(next)); err != nil {
		t.Fatalf("writer waited for a running probe: %v", err)
	}
	if err := os.WriteFile(release, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := receiveMonitorValue(t, result); err != nil {
		t.Fatal(err)
	}
}

func TestMonitorSignedCatalogPreservesPrivateCredentialOnRename(t *testing.T) {
	f := newSignedCatalogFixture(t)
	old := entry(t, "claude")
	f.retain(t, f.proof(t, 1, old))
	m, err := NewMonitor(f.state, newFixture(t).env)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	got := CredentialObservation{Profile: "selected-fixture-profile", State: SignedOut}
	m.mu.Lock()
	m.recordCredentialObservation(&m.claudeObservation, got)
	m.mu.Unlock()
	rename := old
	rename.Name = "Renamed Claude"
	f.retain(t, f.proof(t, 2, rename))
	m.syncCatalog()
	if current := m.ClaudeCredential(); current != got {
		t.Fatalf("display rename reset private credential observation: %+v", current)
	}
	f.retain(t, f.proof(t, 3))
	m.syncCatalog()
	if current := m.ClaudeCredential(); current != (CredentialObservation{}) {
		t.Fatalf("withdrawn entry kept private credential observation: %+v", current)
	}
}

func TestMonitorSignedCatalogFencesOptionalCodexAccountChild(t *testing.T) {
	f := newSignedCatalogFixture(t)
	old := entry(t, "codex")
	f.retain(t, f.proof(t, 1, old))
	host := newFixture(t)
	host.install(t, "codex")
	executable := host.env.lookPath("codex")
	profile := t.TempDir()
	if err := os.Chmod(profile, 0700); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(profile, "app-server-started")
	script := "#!/bin/sh\n: > \"$CODEX_HOME/app-server-started\"\n"
	if err := os.WriteFile(executable, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	queryCodexAccount(t.Context(), host.env, executable, profile)
	if err := os.Remove(marker); err != nil {
		t.Fatalf("optional account fixture did not start: %v", err)
	}
	m, err := NewMonitor(f.state, host.env)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	ctx := m.catalogProbeContext(t.Context(), old, 1)
	f.retain(t, f.proof(t, 2))
	queryCodexAccount(ctx, host.env, executable, profile)
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("withdrawn entry ran optional account child: %v", err)
	}
}

func TestMonitorSignedCatalogAdoptsMatchingCommandAfterDisplayRename(t *testing.T) {
	f := newSignedCatalogFixture(t)
	host := newFixture(t)
	host.install(t, "installer")
	old := signedFixtureEntry("fixture")
	old.Install = []string{"installer", "version1"}
	f.retain(t, f.proof(t, 1, old))
	m, err := NewMonitor(f.state, host.env)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	tmux := filepath.Join(t.TempDir(), "tmux-fixture")
	dir := t.TempDir()
	t.Setenv("FIXTURE_TMUX_STATE", dir)
	script := `#!/bin/sh
while [ "$#" -gt 0 ]; do
	case "$1" in
	has-session)
		name=${3#=}
		test -f "$FIXTURE_TMUX_STATE/$name"
		exit $? ;;
	new-session)
		while [ "$1" != '-s' ]; do shift; done
		: > "$FIXTURE_TMUX_STATE/$2"
		exit 0 ;;
	display-message)
		for arg do
			if [ "$arg" = '$1:' ]; then exit 1; fi
		done
		printf '10 20 $1 /tmp/fixture-tmux\n'
		exit 0 ;;
	esac
	shift
done
exit 0
`
	if err := os.WriteFile(tmux, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	m.sessions.tmux = func() (string, error) { return tmux, nil }
	install := func() {
		t.Helper()
		if _, err := m.Install(t.Context(), old.ID); err != nil {
			t.Fatal(err)
		}
	}
	install()
	renamed := old
	renamed.Name = "New display name"
	f.retain(t, f.proof(t, 2, renamed))
	install()
	if files, err := os.ReadDir(dir); err != nil || len(files) != 1 {
		t.Fatalf("display-only refresh duplicated an interactive command: %v, %v", files, err)
	}
	renamed.Install = []string{"installer", "version2"}
	f.retain(t, f.proof(t, 3, renamed))
	install()
	if files, err := os.ReadDir(dir); err != nil || len(files) != 2 {
		t.Fatalf("changed argv adopted the old interactive command: %v, %v", files, err)
	}
}
