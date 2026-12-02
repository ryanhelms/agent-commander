//go:build darwin && cgo

package devicekeys

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"unicode/utf8"

	"agentcommander.network/hostkit/keychain"
)

type deviceKeychain struct {
	account string
	store   *keychain.Store
}

func (deviceKeychain) KeychainBacked() bool { return true }

func keychainError(operation string, status int32) error {
	switch status {
	case -128, -25293, -25308, -25315, -25291, -25320, -60008:
		return fmt.Errorf("%s Keychain item (OSStatus %d): %w", operation, status, ErrKeychainAccess)
	default:
		return fmt.Errorf("%s Keychain item (OSStatus %d)", operation, status)
	}
}

func Keychain(account string) (Store, error) {
	if account == "" || len(account) > 512 || strings.ContainsRune(account, 0) || !utf8.ValidString(account) {
		return nil, errors.New("invalid Keychain account")
	}
	store, err := keychain.New("Agent Commander Multiplayer", keychain.Options{})
	if err != nil {
		return nil, err
	}
	return deviceKeychain{account: account, store: store}, nil
}

func (s deviceKeychain) Load() ([]byte, error) {
	data, err := s.store.Load(s.account)
	if err == nil {
		return data, nil
	}
	var status keychain.StatusError
	if errors.As(err, &status) {
		if status.Status == -25300 {
			return nil, os.ErrNotExist
		}
		return nil, keychainError("read", status.Status)
	}
	return nil, err
}

func (s deviceKeychain) Save(data []byte) error {
	if len(data) == 0 || len(data) > maxRecord {
		return errors.New("invalid credential record size")
	}
	if err := s.store.Save(s.account, data); err != nil {
		var status keychain.StatusError
		if errors.As(err, &status) {
			return keychainError("write", status.Status)
		}
		return err
	}
	return nil
}

func (s deviceKeychain) Delete() error {
	if err := s.store.Delete(s.account); err != nil {
		var status keychain.StatusError
		if errors.As(err, &status) {
			if status.Status == -25300 {
				return nil
			}
			return fmt.Errorf("remove Keychain item (OSStatus %d)", status.Status)
		}
		return err
	}
	return nil
}
