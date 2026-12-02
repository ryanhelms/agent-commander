//go:build darwin || linux

package privatestore

import "errors"

// InjectRecoveryIntentFailureForTest exposes the existing test checkpoint to
// the external-package integration test; it is not compiled in production.
func InjectRecoveryIntentFailureForTest(store *InstanceStore) {
	store.checkpoint = func(stage string) error {
		if stage == "intent" {
			return errors.New("test interruption after durable intent")
		}
		return nil
	}
}
