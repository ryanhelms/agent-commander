//go:build darwin

package privatestore

import (
	"testing"

	"golang.org/x/sys/unix"
)

// Synthetic statfs data only: no mount, file or directory operations.
func TestBrokerMountMetadataInMemory(t *testing.T) {
	valid := unix.Statfs_t{Fsid: unix.Fsid{Val: [2]int32{1, 2}}, Flags: unix.MNT_LOCAL}
	copy(valid.Fstypename[:], "apfs")
	copy(valid.Mntonname[:], "/")
	copy(valid.Mntfromname[:], "/dev/example")
	baseline, err := brokerMountMetadata(valid)
	if err != nil {
		t.Fatalf("valid metadata: %v", err)
	}
	unchanged, err := brokerMountMetadata(valid)
	if err != nil || unchanged != baseline {
		t.Fatal("unchanged mount metadata did not match")
	}
	// These flags are not used as identity; only the required mount properties
	// above participate in the decision, avoiding unnecessary invalidation.
	harmless := valid
	harmless.Flags |= unix.MNT_NOEXEC
	unchanged, err = brokerMountMetadata(harmless)
	if err != nil || unchanged != baseline {
		t.Fatal("unrelated flag invalidated identical mount evidence")
	}
	for _, tc := range []struct {
		name      string
		modify    func(*unix.Statfs_t)
		wantError bool
	}{
		{"nonroot mount owner", func(s *unix.Statfs_t) { s.Owner = 501 }, true},
		{"unknown fsid", func(s *unix.Statfs_t) { s.Fsid = unix.Fsid{} }, true},
		{"empty source", func(s *unix.Statfs_t) { s.Mntfromname = [1024]byte{} }, true},
		{"unterminated source", func(s *unix.Statfs_t) {
			for i := range s.Mntfromname {
				s.Mntfromname[i] = 'x'
			}
		}, true},
		{"source at capacity", func(s *unix.Statfs_t) {
			for i := 0; i < len(s.Mntfromname)-1; i++ {
				s.Mntfromname[i] = 'x'
			}
		}, true},
		{"empty mountpoint", func(s *unix.Statfs_t) { s.Mntonname = [1024]byte{} }, true},
		{"unterminated mountpoint", func(s *unix.Statfs_t) {
			for i := range s.Mntonname {
				s.Mntonname[i] = '/'
			}
		}, true},
		{"mountpoint at capacity", func(s *unix.Statfs_t) {
			for i := 0; i < len(s.Mntonname)-1; i++ {
				s.Mntonname[i] = '/'
			}
		}, true},
		{"relative mountpoint", func(s *unix.Statfs_t) { s.Mntonname = [1024]byte{}; copy(s.Mntonname[:], "relative") }, true},
		{"ignored ownership", func(s *unix.Statfs_t) { s.Flags |= unix.MNT_IGNORE_OWNERSHIP }, true},
		{"union mount", func(s *unix.Statfs_t) { s.Flags |= unix.MNT_UNION }, true},
		{"nonlocal", func(s *unix.Statfs_t) { s.Flags &^= unix.MNT_LOCAL }, true},
		{"unsupported type", func(s *unix.Statfs_t) { s.Fstypename = [16]byte{}; copy(s.Fstypename[:], "fuse") }, true},
		{"empty type", func(s *unix.Statfs_t) { s.Fstypename = [16]byte{} }, true},
		{"changed fsid", func(s *unix.Statfs_t) { s.Fsid.Val[1]++ }, false},
		{"changed mountpoint", func(s *unix.Statfs_t) { s.Mntonname = [1024]byte{}; copy(s.Mntonname[:], "/other") }, false},
		{"changed source", func(s *unix.Statfs_t) { s.Mntfromname = [1024]byte{}; copy(s.Mntfromname[:], "/dev/other") }, false},
		{"changed type", func(s *unix.Statfs_t) { s.Fstypename = [16]byte{}; copy(s.Fstypename[:], "hfs") }, false},
		{"changed subtype", func(s *unix.Statfs_t) { s.Fssubtype++ }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := valid
			tc.modify(&st)
			got, err := brokerMountMetadata(st)
			if (err != nil) != tc.wantError {
				t.Fatalf("metadata error = %v, want error %t", err, tc.wantError)
			}
			if err == nil && got == baseline {
				t.Fatal("changed mount metadata matched baseline")
			}
		})
	}
}

func TestBrokerMountChainMatchesInMemory(t *testing.T) {
	root := brokerMountEvidence{id: unix.Fsid{Val: [2]int32{1, 2}}, name: "/", source: "disk1", fsType: "apfs"}
	leaf := brokerMountEvidence{id: unix.Fsid{Val: [2]int32{3, 4}}, name: "/state", source: "disk2", fsType: "apfs"}
	expected := []brokerMountEvidence{root, leaf}
	if !brokerMountChainMatches(expected, []brokerMountEvidence{root, leaf}) {
		t.Fatal("unchanged chain rejected")
	}
	changedRoot := root
	changedRoot.source = "different"
	for _, observed := range [][]brokerMountEvidence{
		nil,
		{root},
		{changedRoot, leaf},
		{leaf, root},
	} {
		if brokerMountChainMatches(expected, observed) {
			t.Fatal("incomplete or changed chain accepted")
		}
	}
	if brokerMountChainMatches(nil, nil) {
		t.Fatal("empty chains accepted")
	}
}
