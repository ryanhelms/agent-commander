//go:build !darwin && !linux

package privatestore

import "errors"

var ErrLegacyOverlap = errors.New("legacy source overlaps protected store")

func (*InstanceStore) CheckLegacyDirectory(*LegacyDirectory) error { return ErrUnsupported }
func (*InstanceStore) CheckLegacyDirectoryForRecovery(*LegacyDirectory, PendingTransaction) error {
	return ErrUnsupported
}
