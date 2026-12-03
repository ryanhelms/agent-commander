package service

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"

	"agentcommander/internal/toolregistry"
)

// These tests use read-only filesystem checks of an absent grant path. They do
// not establish behavior for actual grant changes or revocation.
func absentRetryStateDir(t *testing.T) string {
	t.Helper()
	const parent = "/var/empty"
	info, err := os.Lstat(parent)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0o022 != 0 {
		t.Skip("the expected system directory is unavailable")
	}
	owner, ok := info.Sys().(*syscall.Stat_t)
	if !ok || owner.Uid != 0 {
		t.Skip("the expected system directory is not root-owned")
	}
	stateDir := filepath.Join(parent, "agent-commander-issue-580-absent-retry-fixture")
	if _, err := os.Lstat(stateDir); !errors.Is(err, os.ErrNotExist) {
		t.Skip("the synthetic state directory is not confirmed absent")
	}
	return stateDir
}

func TestToolBindingRetryStateWithMissingGrantInMemory(t *testing.T) {
	stateDir := absentRetryStateDir(t)
	now := time.Unix(1_700_000_000, 0)
	old := &toolGeneration{registry: &toolregistry.Registry{}}
	b := &toolBinding{
		stateDir:  stateDir,
		now:       func() time.Time { return now },
		signature: "-;",
		current:   old,
		pins:      map[string]*toolGeneration{"old": old},
		loadErr:   errors.New("synthetic prior failure"),
		nextRetry: now.Add(toolLoadRetryInterval),
	}
	if b.fileSignature() != "-;" {
		t.Skip("the synthetic grant path is not absent")
	}
	callbacks := 0
	b.onLoad = func(g *toolGeneration) {
		callbacks++
		if current, loadErr := b.state(); current != g || loadErr != nil {
			t.Error("callback did not observe a published generation")
		}
	}

	b.refresh()
	now = now.Add(toolLoadRetryInterval - time.Nanosecond)
	b.refresh()
	if current, loadErr := b.state(); current != old || loadErr == nil || callbacks != 0 {
		t.Fatal("reload did not remain failed until the retry deadline")
	}

	now = now.Add(time.Nanosecond)
	b.refresh()
	current, loadErr := b.state()
	if loadErr != nil || current == nil || current == old || callbacks != 1 {
		t.Fatal("retry did not publish a new generation")
	}
	if b.fileSignature() != "-;" {
		t.Fatal("synthetic grant path changed during the retry")
	}
	if b.pins["old"] != old || b.pins["old"] == current {
		t.Fatal("the previous pin did not remain retired")
	}
	b.pin("new")
	if b.pins["new"] != current {
		t.Fatal("new pin did not receive the recovered generation")
	}
	b.refresh()
	if callbacks != 1 {
		t.Fatal("an unchanged successful load was repeated")
	}
}

func TestToolBindingChangedSignatureConcurrentRetry(t *testing.T) {
	stateDir := absentRetryStateDir(t)
	now := time.Unix(1_700_000_000, 0)
	old := &toolGeneration{registry: &toolregistry.Registry{}}
	b := &toolBinding{
		stateDir:  stateDir,
		now:       func() time.Time { return now },
		signature: "synthetic-previous-signature",
		current:   old,
		pins:      map[string]*toolGeneration{"old": old},
		loadErr:   errors.New("synthetic prior failure"),
		nextRetry: now.Add(toolLoadRetryInterval),
	}
	if b.fileSignature() != "-;" {
		t.Skip("the synthetic grant path is not absent")
	}
	var published []*toolGeneration
	b.onLoad = func(g *toolGeneration) { published = append(published, g) }

	const callers = 32
	start := make(chan struct{})
	var done sync.WaitGroup
	done.Add(callers)
	for i := 0; i < callers; i++ {
		go func() {
			defer done.Done()
			<-start
			b.refresh()
		}()
	}
	close(start)
	done.Wait()

	current, loadErr := b.state()
	if loadErr != nil || current == nil || current == old || len(published) != 1 || published[0] != current {
		t.Fatal("concurrent changed-signature retries did not publish one new generation")
	}
	if b.fileSignature() != "-;" || b.signature != "-;" || !b.nextRetry.IsZero() {
		t.Fatal("the missing signature or retry state was not preserved")
	}
	if b.pins["old"] != old || b.pins["old"] == current {
		t.Fatal("the old pin did not remain retired")
	}
	b.pin("new")
	if b.pins["new"] != current {
		t.Fatal("new pin did not receive the published generation")
	}
}
