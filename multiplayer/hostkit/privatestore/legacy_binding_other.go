//go:build !darwin && !linux

package privatestore

func (*InstanceStore) CheckLegacyDirectory(*LegacyDirectory) error { return ErrUnsupported }
func (*InstanceStore) CheckLegacyDirectoryForRecovery(*LegacyDirectory, PendingTransaction) error {
	return ErrUnsupported
}
