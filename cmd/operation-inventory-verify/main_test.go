//go:build darwin || linux

package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"agentcommander/internal/operationinventory"
)

func TestMain(m *testing.M) {
	if os.Getenv("COMMANDER_VERIFY_SUBPROCESS") == "1" {
		main()
		return
	}
	os.Exit(m.Run())
}
func TestStandaloneComparison(t *testing.T) {
	raw, err := os.ReadFile("../../cmd/agentctl/testdata/operation-inventory.json")
	if err != nil {
		t.Fatal(err)
	}
	h := sha256.Sum256(raw)
	digest := hex.EncodeToString(h[:])
	c := operationinventory.Context{Version: 1, Base: strings.Repeat("1", 40), Head: strings.Repeat("2", 40), MergeTree: strings.Repeat("3", 40), CollectorSHA256: strings.Repeat("4", 64), VerifierSHA256: strings.Repeat("5", 64), BaseInventorySHA256: digest, CandidateInventorySHA256: digest}
	e := operationinventory.Evidence{Version: 1, Context: c, Closures: []operationinventory.Closure{}}
	for _, scope := range []string{"dynamic/frontend", "dynamic/network", "dynamic/plugin-generations"} {
		e.Coverage = append(e.Coverage, operationinventory.Coverage{Scope: scope, Complete: true, EvidenceSHA256: strings.Repeat("6", 64)})
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	write := func(name string, b []byte) string {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, b, 0600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	ctx, _ := json.Marshal(c)
	ev, _ := json.Marshal(e)
	base := write("base", raw)
	candidate := write("candidate", raw)
	context := write("context", ctx)
	evidence := write("evidence", ev)
	invoke := func(args ...string) ([]byte, error) {
		cmd := exec.Command(os.Args[0], args...)
		cmd.Env = append(os.Environ(), "COMMANDER_VERIFY_SUBPROCESS=1")
		return cmd.CombinedOutput()
	}
	args := []string{"-base", base, "-candidate", candidate, "-context", context, "-evidence", evidence}
	out, err := invoke(args...)
	if err != nil {
		t.Fatalf("standalone failed: %v: %s", err, out)
	}
	var result operationinventory.Result
	if err := json.Unmarshal(out, &result); err != nil || result.Context != c || len(result.EvidenceSHA256) != 64 {
		t.Fatalf("unexpected result %s (%v)", out, err)
	}
	if err := os.WriteFile(evidence, []byte(`{"version":1}`), 0600); err != nil {
		t.Fatal(err)
	}
	if out, err := invoke(args...); err == nil {
		t.Fatalf("accepted malformed evidence: %s", out)
	}
	if out, err := invoke("-base", base); err == nil {
		t.Fatalf("accepted missing inputs: %s", out)
	}
}
