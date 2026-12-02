//go:build !darwin && !linux

package privatestore

import "errors"

var ErrUnsupported = errors.New("private directory validation is unsupported on this platform")
var ErrRepositoryPlacement = errors.New("security store overlaps a repository")
var ErrStoreBusy = errors.New("security store is already open")
var ErrWriteUncertain = errors.New("private store write may have committed")

type CheckoutRoots func() ([]string, error)

type Directory struct{}
type LegacyDirectory struct{}

func OpenDirectory(string) (*Directory, error)             { return nil, ErrUnsupported }
func OpenLegacyDirectory(string) (*LegacyDirectory, error) { return nil, ErrUnsupported }
func (*LegacyDirectory) Close() error                      { return ErrUnsupported }
func (*LegacyDirectory) ReadEntry(string, int64) ([]byte, bool, error) {
	return nil, false, ErrUnsupported
}
func OpenSecurityStore(string, CheckoutRoots) (*Directory, error) { return nil, ErrUnsupported }
func (*Directory) Close() error                                   { return ErrUnsupported }
func (*Directory) Read(string, int64) ([]byte, error)             { return nil, ErrUnsupported }
func (*Directory) ReadEntry(string, int64) ([]byte, bool, error)  { return nil, false, ErrUnsupported }
func (*Directory) WriteAtomic(string, []byte) error               { return ErrUnsupported }
func (*Directory) UpdateAtomic(string, int64, func([]byte, bool) ([]byte, error)) error {
	return ErrUnsupported
}
