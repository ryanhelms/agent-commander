//go:build !darwin && !linux

package privatestore

import (
	"context"
	"errors"
)

var (
	ErrInstanceStoreUninitialized    = errors.New("instance security store is not initialized")
	ErrInstanceStoreInitialized      = errors.New("instance security store is already initialized")
	ErrInstanceStoreRecoveryRequired = errors.New("instance security store requires recovery")
	ErrInstanceStoreOutcomeUncertain = errors.New("instance security store outcome requires reconciliation")
	ErrTransactionRecoveryRequired   = errors.New("instance store transaction requires recovery")
	ErrTransactionConflict           = errors.New("instance store transaction conflicts with current record")
	ErrTransactionIdentityMismatch   = errors.New("pending transaction identity mismatch")
)

type InstanceStore struct{}
type PendingTransaction struct {
	InstanceID  string `json:"instance_id"`
	Record      string `json:"record"`
	OperationID string `json:"operation_id"`
}

func InitializeInstanceStore(string, CheckoutRoots) (*InstanceStore, error) {
	return nil, ErrUnsupported
}
func OpenInstanceStore(string, CheckoutRoots) (*InstanceStore, error)    { return nil, ErrUnsupported }
func RecoverInstanceStore(string, CheckoutRoots) (*InstanceStore, error) { return nil, ErrUnsupported }
func (*InstanceStore) Close() error                                      { return ErrUnsupported }
func (*InstanceStore) InstanceID() (string, error)                       { return "", ErrUnsupported }
func (*InstanceStore) CheckStateDirectory(string) error                  { return ErrUnsupported }
func (*InstanceStore) CheckStateDirectoryForRecovery(string, PendingTransaction) error {
	return ErrUnsupported
}
func (*InstanceStore) ReadEntry(string, int64) ([]byte, bool, error) {
	return nil, false, ErrUnsupported
}
func (*InstanceStore) UpdateAtomic(string, int64, func([]byte, bool) ([]byte, error)) error {
	return ErrUnsupported
}
func (*InstanceStore) View(context.Context, string, int64, func([]byte, bool) error) error {
	return ErrUnsupported
}
func (*InstanceStore) Pending() (PendingTransaction, bool, error) {
	return PendingTransaction{}, false, ErrUnsupported
}
func (*InstanceStore) Recover(PendingTransaction) error                        { return ErrUnsupported }
func (*InstanceStore) RecoverWithReplacement(PendingTransaction, []byte) error { return ErrUnsupported }
