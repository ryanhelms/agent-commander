// Package keychain provides generic-password operations. Caller identity and
// item access are enforced by macOS; this package does not isolate processes
// with the same user or provide compare-and-swap transactions.
package keychain

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

const MaxItemSize = 1 << 20

var ErrUnavailable = errors.New("native Keychain is unavailable")

// ErrNonInteractiveUnavailable prevents consumers from relying on an
// unverified no-prompt guarantee for locked or inaccessible Keychain items.
var ErrNonInteractiveUnavailable = errors.New("noninteractive Keychain access is not verified")

// StatusError retains the Security.framework status without including data.
type StatusError struct{ Status int32 }

func (e StatusError) Error() string { return fmt.Sprintf("Keychain OSStatus %d", e.Status) }

// Options selects interaction and lookup behavior. The zero value preserves
// Security.framework's default search list and interactive behavior.
// DefaultOnly selects and pins the default Keychain for each call. It does
// not verify that the selected Keychain remains the default during the call
// or across calls. Protocols that need a stable Keychain identity must verify
// and bind that identity separately. NonInteractive requests a no-UI failure;
// enforcement depends on the host OS and the item's access configuration.
type Options struct {
	// NonInteractive is unavailable until locked-item access is verified to
	// complete without presenting an authentication prompt.
	NonInteractive bool
	DefaultOnly    bool
}

type backend interface {
	load(service, account string, options Options) ([]byte, error)
	create(service, account string, value []byte, options Options) error
	save(service, account string, value []byte, options Options) error
	delete(service, account string, options Options) error
	accounts(service string, limit int, options Options) ([]string, error)
}

type Store struct {
	service string
	options Options
	backend backend
}

func validName(value string) bool {
	return value != "" && len(value) <= 512 && !strings.ContainsRune(value, 0) && utf8.ValidString(value)
}

// New opens a namespace. It does not read or create a Keychain item.
func New(service string, options Options) (*Store, error) {
	if options.NonInteractive {
		return nil, ErrNonInteractiveUnavailable
	}
	return newStore(service, options, platformBackend())
}

func newStore(service string, options Options, b backend) (*Store, error) {
	if !validName(service) {
		return nil, errors.New("invalid Keychain service")
	}
	if b == nil {
		return nil, ErrUnavailable
	}
	return &Store{service: service, options: options, backend: b}, nil
}

func (s *Store) Load(account string) ([]byte, error) {
	if !validName(account) {
		return nil, errors.New("invalid Keychain account")
	}
	return s.backend.load(s.service, account, s.options)
}

// Create is exclusive. A duplicate is returned as a StatusError.
func (s *Store) Create(account string, value []byte) error {
	if !validName(account) || len(value) == 0 || len(value) > MaxItemSize {
		return errors.New("invalid Keychain item")
	}
	return s.backend.create(s.service, account, value, s.options)
}

// Save preserves the existing update-then-add behavior. Concurrent writers
// need external serialization; this operation is not compare-and-swap.
func (s *Store) Save(account string, value []byte) error {
	if !validName(account) || len(value) == 0 || len(value) > MaxItemSize {
		return errors.New("invalid Keychain item")
	}
	return s.backend.save(s.service, account, value, s.options)
}

func (s *Store) Delete(account string) error {
	if !validName(account) {
		return errors.New("invalid Keychain account")
	}
	return s.backend.delete(s.service, account, s.options)
}

// Accounts lists attributes only and refuses results beyond limit.
func (s *Store) Accounts(limit int) ([]string, error) {
	if limit < 1 || limit > 8192 {
		return nil, errors.New("invalid Keychain account limit")
	}
	return s.backend.accounts(s.service, limit, s.options)
}
