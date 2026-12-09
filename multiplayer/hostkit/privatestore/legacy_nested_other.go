//go:build !darwin && !linux

package privatestore

import "errors"

var ErrLegacyBounds = errors.New("legacy nested read exceeds limits")
var ErrLegacyChanged = errors.New("legacy nested source changed")

func (*LegacyDirectory) ListNested([]string, int) ([]string, bool, error) {
	return nil, false, ErrUnsupported
}
func (*LegacyDirectory) ReadNestedEntry([]string, string, int64) ([]byte, bool, error) {
	return nil, false, ErrUnsupported
}
