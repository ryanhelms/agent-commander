package devicekeys

import (
	"bytes"
	"errors"
	"os"
	"testing"

	"github.com/godbus/dbus/v5"
)

func TestSystemStoreUnavailableIsNotMissing(t *testing.T) {
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path="+t.TempDir()+"/absent")
	store, err := System("test-device")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Load(); !errors.Is(err, errSecretUnavailable) || errors.Is(err, os.ErrNotExist) {
		t.Fatalf("load unavailable store: %v", err)
	}
	if err := store.Save([]byte("test data")); !errors.Is(err, errSecretUnavailable) {
		t.Fatalf("save to unavailable store: %v", err)
	}
}

func TestSystemStoreSecretService(t *testing.T) {
	if os.Getenv("COMMANDER_TEST_SECRET_SERVICE") != "1" {
		t.Skip("requires an isolated test user's Secret Service")
	}
	first, err := System("commander-test-one")
	if err != nil {
		t.Fatal(err)
	}
	second, err := System("commander-test-two")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = first.Delete(); _ = second.Delete() })
	if _, err := first.Load(); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("load missing entry: %v", err)
	}
	if err := first.Save([]byte("test device A")); err != nil {
		t.Fatal(err)
	}
	if err := second.Save([]byte("test device B")); err != nil {
		t.Fatal(err)
	}
	want := []byte("test device A updated")
	if err := first.Save(want); err != nil {
		t.Fatal(err)
	}
	reopened, err := System("commander-test-one")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := reopened.Load(); err != nil || !bytes.Equal(got, want) {
		t.Fatalf("reopen updated entry: %v", err)
	}
	if err := reopened.Delete(); err != nil {
		t.Fatal(err)
	}
	if _, err := first.Load(); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("load deleted entry: %v", err)
	}
	if got, err := second.Load(); err != nil || !bytes.Equal(got, []byte("test device B")) {
		t.Fatalf("load distinct entry: %v", err)
	}
	if err := second.Delete(); err != nil {
		t.Fatal(err)
	}
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	service := conn.Object(secretBus, secretRoot)
	var path, prompt dbus.ObjectPath
	var locked []dbus.ObjectPath
	if err := service.Call(secretPrefix+"Service.ReadAlias", 0, "default").Store(&path); err != nil {
		t.Fatal(err)
	}
	if err := service.Call(secretPrefix+"Service.Lock", 0, []dbus.ObjectPath{path}).Store(&locked, &prompt); err != nil {
		t.Fatal(err)
	}
	if _, err := first.Load(); !errors.Is(err, errSecretLocked) || errors.Is(err, os.ErrNotExist) {
		t.Fatalf("load locked collection: %v", err)
	}
}
