package privatestore

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestDirectoryRejectsInheritedACL(t *testing.T) {
	dir := privateTestDirectory(t)
	out, err := exec.Command("/bin/chmod", "+a", "everyone allow read,readattr,readextattr,readsecurity,file_inherit", dir).CombinedOutput()
	if err != nil {
		t.Fatalf("set ACL: %v: %s", err, out)
	}
	if store, err := OpenDirectory(dir); err == nil {
		store.Close()
		t.Fatal("accepted directory with inherited ACL")
	}
}

func TestDirectoryAcceptsDenyOnlyAncestorACL(t *testing.T) {
	dir := privateTestDirectory(t)
	out, err := exec.Command("/bin/chmod", "+a", "everyone deny delete", dir).CombinedOutput()
	if err != nil {
		t.Fatalf("set ACL: %v: %s", err, out)
	}
	t.Cleanup(func() { _ = exec.Command("/bin/chmod", "-N", dir).Run() })
	child := filepath.Join(dir, "store")
	if err := os.Mkdir(child, 0700); err != nil {
		t.Fatal(err)
	}
	store, err := OpenDirectory(child)
	if err != nil {
		t.Fatal(err)
	}
	store.Close()
}

func TestDirectoryRealHomeACL(t *testing.T) {
	if os.Getenv("COMMANDER_TEST_ACTUAL_HOME") != "1" {
		t.Skip("requires a disposable directory in the actual home")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp(home, ".commander-private-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	store, err := OpenDirectory(dir)
	if err != nil {
		t.Fatal(err)
	}
	store.Close()
}
