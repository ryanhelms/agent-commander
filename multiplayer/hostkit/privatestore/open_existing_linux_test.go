//go:build linux

package privatestore

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestOpenExistingUnsupportedOverlayDoesNotCreate(t *testing.T) {
	var fs unix.Statfs_t
	if err := unix.Statfs("/", &fs); err != nil {
		t.Fatal(err)
	}
	if uint64(fs.Type) != unix.OVERLAYFS_SUPER_MAGIC {
		t.Skip("root is not overlay")
	}
	base, err := os.MkdirTemp("", "commander-existing-overlay-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(base)
	home, state := filepath.Join(base, "home"), filepath.Join(base, "state")
	for _, dir := range []string{home, state, filepath.Join(home, ".agent-commander"), filepath.Join(home, ".agent-commander", "security"), filepath.Join(home, ".agent-commander", "security", "registry")} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	before := existingFixtureTree(t, base)
	dir, err := openInstanceStore(home, state, noCheckouts)
	if dir != nil {
		_ = dir.Close()
	}
	if err == nil || !strings.Contains(err.Error(), "filesystem ACL semantics are unsupported") {
		t.Fatalf("unsupported overlay accepted: %v", err)
	}
	assertExistingFixtureUnchanged(t, base, before)
}
