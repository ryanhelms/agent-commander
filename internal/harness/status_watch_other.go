//go:build !darwin || !cgo

package harness

func newStatusChangeWatcher() (statusChangeWatcher, error) {
	return nil, nil
}
