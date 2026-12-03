//go:build darwin

package privatestore

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// Read-only platform probe: /private is a system firmlink to the Data volume.
// The Data volume root is a physical parent hidden from /private's visible
// ancestry. It must not be inferred disjoint from a private target beneath it.
// This exercises one known system layout, not every possible APFS alias.
func TestProspectiveHiddenDataFirmlinkParentFailsClosed(t *testing.T) {
	visible := "/private/tmp"
	physical := "/System/Volumes/Data/private/tmp"
	a, errA := os.Stat(visible)
	b, errB := os.Stat(physical)
	if errA != nil || errB != nil || !os.SameFile(a, b) {
		t.Skip("system Data firmlink layout unavailable")
	}
	base, err := os.MkdirTemp(visible, "commander-firmlink-probe-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		// The fixture is empty; never recursively remove a replaced path.
		if err := os.Remove(base); err != nil {
			t.Errorf("remove fixture: %v", err)
		}
	})
	visibleRoot, err := filepath.EvalSymlinks(base)
	if err != nil {
		t.Fatal(err)
	}
	home, err := OpenLegacyDirectory(visibleRoot)
	if err != nil {
		t.Fatal(err)
	}
	defer home.Close()
	checkout, err := openTopologyPath("/System/Volumes/Data")
	if err != nil {
		t.Fatal(err)
	}
	defer closeTopologyPath(checkout)
	if err := comparableMountTopology(home.dir.dirs, checkout); !errors.Is(err, ErrInstanceIdentityUnavailable) {
		t.Fatalf("hidden Data firmlink parent was treated as disjoint: %v", err)
	}
}
