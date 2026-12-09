package device

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestReceiptStageRejectsGrantedACL(t *testing.T) {
	a, store, _, _ := policyStageFixture(t)
	ledger := filepath.Join(a.cfg.Dir, key(a.creds.Session.User), "device-action-receipts")
	if err := os.MkdirAll(ledger, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(ledger, "prior.json")
	if err := os.WriteFile(path, []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("/bin/chmod", "+a", "everyone allow read", path).CombinedOutput(); err != nil {
		t.Fatalf("set ACL: %v: %s", err, out)
	}
	if err := a.StageCurrentActionReceipts(context.Background(), store); err == nil {
		t.Fatal("accepted receipt ACL grant")
	}
}
