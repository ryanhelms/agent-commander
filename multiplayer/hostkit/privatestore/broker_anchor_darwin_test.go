//go:build darwin

package privatestore

import (
	"os"
	"testing"

	"golang.org/x/sys/unix"
)

// Pure metadata checks only. These do not prove ACLs, mount identity,
// repository exclusion or the behavior of a real privileged process.
func TestBrokerAnchorMode(t *testing.T) {
	for _, tc := range []struct {
		name       string
		uid, mode  uint32
		leaf, want bool
	}{
		{"root private leaf", 0, unix.S_IFDIR | 0700, true, true},
		{"root searchable ancestor", 0, unix.S_IFDIR | 0755, false, true},
		{"nonroot owner", 501, unix.S_IFDIR | 0700, true, false},
		{"public leaf", 0, unix.S_IFDIR | 0755, true, false},
		{"group writable", 0, unix.S_IFDIR | 0775, false, false},
		{"sticky writable", 0, unix.S_IFDIR | 01777, false, false},
		{"special leaf", 0, unix.S_IFDIR | 04700, true, false},
		{"regular file", 0, unix.S_IFREG | 0600, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := brokerAnchorMode(tc.uid, tc.mode, tc.leaf); got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestBrokerAnchorRefusesUnprivilegedCaller(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("requires an unprivileged caller")
	}
	anchor, err := OpenBrokerAnchor()
	if anchor != nil || err != ErrBrokerAnchorUnavailable {
		t.Fatal("unprivileged caller obtained a broker anchor")
	}
}

func TestClosedBrokerAnchorIsUnavailable(t *testing.T) {
	var anchor *BrokerAnchor
	if anchor.Validate() != ErrBrokerAnchorUnavailable || anchor.Close() != ErrBrokerAnchorUnavailable {
		t.Fatal("nil anchor did not fail closed")
	}
}
