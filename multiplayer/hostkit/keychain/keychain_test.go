package keychain

import (
	"errors"
	"slices"
	"testing"
)

type fakeBackend struct {
	values                      map[string][]byte
	service, account, operation string
	options                     Options
}

func TestNonInteractiveAccessUnavailable(t *testing.T) {
	if _, err := New("test-service", Options{NonInteractive: true}); !errors.Is(err, ErrNonInteractiveUnavailable) {
		t.Fatalf("noninteractive access was not refused: %v", err)
	}
}

func (f *fakeBackend) record(service, account, operation string, options Options) {
	f.service, f.account, f.operation, f.options = service, account, operation, options
}

func (f *fakeBackend) load(service, account string, options Options) ([]byte, error) {
	f.record(service, account, "load", options)
	value, ok := f.values[account]
	if !ok {
		return nil, StatusError{Status: -25300}
	}
	return slices.Clone(value), nil
}

func (f *fakeBackend) create(service, account string, value []byte, options Options) error {
	f.record(service, account, "create", options)
	if _, ok := f.values[account]; ok {
		return StatusError{Status: -25299}
	}
	f.values[account] = slices.Clone(value)
	return nil
}

func (f *fakeBackend) save(service, account string, value []byte, options Options) error {
	f.record(service, account, "save", options)
	f.values[account] = slices.Clone(value)
	return nil
}

func (f *fakeBackend) delete(service, account string, options Options) error {
	f.record(service, account, "delete", options)
	delete(f.values, account)
	return nil
}

func (f *fakeBackend) accounts(service string, limit int, options Options) ([]string, error) {
	f.record(service, "", "accounts", options)
	if len(f.values) > limit {
		return nil, StatusError{Status: -26275}
	}
	accounts := make([]string, 0, len(f.values))
	for account := range f.values {
		accounts = append(accounts, account)
	}
	slices.Sort(accounts)
	return accounts, nil
}

func TestStoreDelegatesExactNamespaceOptionsAndExclusiveCreate(t *testing.T) {
	b := &fakeBackend{values: map[string][]byte{}}
	options := Options{NonInteractive: true, DefaultOnly: true}
	s, err := newStore("Agent Commander Client Enrollment", options, b)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Create("account", []byte("first")); err != nil {
		t.Fatal(err)
	}
	if b.operation != "create" || b.service != "Agent Commander Client Enrollment" || b.account != "account" || b.options != options {
		t.Fatalf("wrong delegation: %+v", b)
	}
	if err := s.Create("account", []byte("second")); err == nil {
		t.Fatal("duplicate create succeeded")
	}
	value, err := s.Load("account")
	if err != nil || string(value) != "first" {
		t.Fatalf("create replaced item: %q %v", value, err)
	}
	if err := s.Save("account", []byte("updated")); err != nil {
		t.Fatal(err)
	}
	value, err = s.Load("account")
	if err != nil || string(value) != "updated" {
		t.Fatalf("save: %q %v", value, err)
	}
	accounts, err := s.Accounts(1)
	if err != nil || !slices.Equal(accounts, []string{"account"}) || b.options != options {
		t.Fatalf("accounts: %v %v", accounts, err)
	}
	if err := s.Delete("account"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Load("account"); err == nil {
		t.Fatal("deleted item remains")
	}
}

func TestStoreRejectsInvalidInputsWithoutCallingBackend(t *testing.T) {
	if _, err := newStore("", Options{}, &fakeBackend{}); err == nil {
		t.Fatal("empty service accepted")
	}
	if _, err := newStore("service", Options{}, nil); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("unavailable backend: %v", err)
	}
	b := &fakeBackend{values: map[string][]byte{}}
	s, err := newStore("service", Options{}, b)
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range [][]byte{nil, make([]byte, MaxItemSize+1)} {
		if err := s.Save("account", value); err == nil {
			t.Fatal("invalid value accepted")
		}
		if err := s.Create("account", value); err == nil {
			t.Fatal("invalid value accepted")
		}
	}
	if _, err := s.Load("\x00"); err == nil {
		t.Fatal("invalid account accepted")
	}
	if err := s.Delete(""); err == nil {
		t.Fatal("empty account accepted")
	}
	if _, err := s.Accounts(0); err == nil {
		t.Fatal("invalid list bound accepted")
	}
	if b.operation != "" {
		t.Fatalf("backend called for invalid input: %s", b.operation)
	}
}
