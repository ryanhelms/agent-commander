//go:build darwin

package privatestore

import (
	"bytes"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// brokerMountEvidence records observations, not proof of source provenance,
// checkout exclusion, alias absence or authorization. The trusted root
// administrator can still replace or change a mount between checks.
type brokerMountEvidence struct {
	id        unix.Fsid
	owner     uint32
	name      string
	source    string
	fsType    string
	fsSubtype uint32
}

func brokerMountString(raw []byte, rejectFull bool) (string, bool) {
	end := bytes.IndexByte(raw, 0)
	if end <= 0 || (rejectFull && end == len(raw)-1) {
		return "", false
	}
	return string(raw[:end]), true
}

// brokerMountMetadata intentionally refuses non-root mounters and union
// mounts, even if a particular deployment could otherwise use them. This is a
// broker-only compatibility restriction, not a general store requirement.
func brokerMountMetadata(st unix.Statfs_t) (brokerMountEvidence, error) {
	// A NUL in the last slot may indicate a truncated path or source.
	name, validName := brokerMountString(st.Mntonname[:], true)
	source, validSource := brokerMountString(st.Mntfromname[:], true)
	fsType, validType := brokerMountString(st.Fstypename[:], false)
	if st.Owner != 0 || st.Fsid == (unix.Fsid{}) || !validName || !filepath.IsAbs(name) ||
		!validSource || !validType || !privateFilesystemSupported(st) || st.Flags&unix.MNT_UNION != 0 {
		return brokerMountEvidence{}, ErrBrokerAnchorUnavailable
	}
	return brokerMountEvidence{id: st.Fsid, owner: st.Owner, name: name, source: source, fsType: fsType, fsSubtype: st.Fssubtype}, nil
}

// A mismatch at any component rejects the complete anchor observation.
func brokerMountChainMatches(expected, observed []brokerMountEvidence) bool {
	if len(expected) == 0 || len(expected) != len(observed) {
		return false
	}
	for i := range expected {
		if expected[i] != observed[i] {
			return false
		}
	}
	return true
}

func readBrokerMount(f *os.File) (brokerMountEvidence, error) {
	var st unix.Statfs_t
	if err := unix.Fstatfs(int(f.Fd()), &st); err != nil {
		return brokerMountEvidence{}, err
	}
	return brokerMountMetadata(st)
}
