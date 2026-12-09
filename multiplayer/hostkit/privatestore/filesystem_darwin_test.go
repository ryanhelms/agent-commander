package privatestore

import (
	"testing"

	"golang.org/x/sys/unix"
)

func TestPrivateFilesystemSupported(t *testing.T) {
	for _, tc := range []struct {
		name  string
		fs    string
		flags uint32
		want  bool
	}{
		{"local APFS", "apfs", unix.MNT_LOCAL, true},
		{"local HFS", "hfs", unix.MNT_LOCAL, true},
		{"APFS ownership disabled", "apfs", unix.MNT_LOCAL | unix.MNT_IGNORE_OWNERSHIP, false},
		{"HFS ownership disabled", "hfs", unix.MNT_LOCAL | unix.MNT_IGNORE_OWNERSHIP, false},
		{"nonlocal APFS", "apfs", 0, false},
		{"nonlocal HFS", "hfs", 0, false},
		{"local unknown", "fuse", unix.MNT_LOCAL, false},
		{"unknown flags alone", "apfs", unix.MNT_IGNORE_OWNERSHIP, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var filesystem unix.Statfs_t
			copy(filesystem.Fstypename[:], tc.fs)
			filesystem.Flags = tc.flags
			if got := privateFilesystemSupported(filesystem); got != tc.want {
				t.Fatalf("privateFilesystemSupported(%q, %#x) = %t, want %t", tc.fs, tc.flags, got, tc.want)
			}
		})
	}
}
