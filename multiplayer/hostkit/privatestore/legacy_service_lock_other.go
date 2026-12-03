//go:build !darwin && !linux

package privatestore

type LegacyServiceLock struct{}

func OpenLegacyServiceLock(string) (*LegacyServiceLock, error) { return nil, ErrUnsupported }
func (*LegacyServiceLock) Validate() error                     { return ErrUnsupported }
func (*LegacyServiceLock) Close() error                        { return ErrUnsupported }
