package privatestore

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestLegacyNestedRejectsGrantedFileACL(t *testing.T) {
	root, source := nestedFixture(t)
	path := filepath.Join(root, "user", "receipts", "receipt.json")
	if err := os.WriteFile(path, []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("/bin/chmod", "+a", "everyone allow read", path).CombinedOutput(); err != nil {
		t.Fatalf("set ACL: %v: %s", err, out)
	}
	if _, _, err := source.ReadNestedEntry([]string{"user", "receipts"}, "receipt.json", 100); err == nil {
		t.Fatal("accepted file ACL grant")
	}
}
