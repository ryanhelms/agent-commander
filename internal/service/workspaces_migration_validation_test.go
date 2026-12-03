package service

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"agentcommander.network/hostkit/argumentdigest"
)

func TestWorkspaceMigrationValidation(t *testing.T) {
	valid := `{"format":1,"plugin":"commander.workspaces","section":"commander.workspaces.catalog","version":1,"value":{"personal_workspace":{"id":"ws-1","name":"Personal"},"workspace_roots":{"ws-1":{"mac":"/a","MAC":"/b"}},"project_roots":{"p-1":{"host":"app","HOST":"other"}}}}`
	doc, err := validateWorkspaceMigrationDocument([]byte(valid))
	if err != nil || doc.Personal == nil || doc.Personal.ID != "ws-1" || len(doc.WorkspaceRoots["ws-1"]) != 2 || len(doc.ProjectRoots["p-1"]) != 2 {
		t.Fatalf("valid case-distinct maps rejected: %v", err)
	}
	for name, raw := range map[string]string{
		"envelope alias":           strings.Replace(valid, `"plugin":"commander.workspaces"`, `"plugin":"commander.workspaces","PLUGIN":"commander.workspaces"`, 1),
		"value alias":              strings.Replace(valid, `"personal_workspace":`, `"PERSONAL_WORKSPACE":{"id":"a","name":"A"},"personal_workspace":`, 1),
		"identity alias":           strings.Replace(valid, `"id":"ws-1"`, `"id":"ws-1","ID":"ws-1"`, 1),
		"escaped duplicate":        strings.Replace(valid, `"mac":"/a"`, `"mac":"/a","\u006dac":"/a"`, 1),
		"invalid identity unicode": strings.Replace(valid, `"ws-1"`, `"\ud800"`, 1),
		"invalid unknown unicode":  strings.Replace(valid, `"format":1`, `"unknown":"\ud800","format":1`, 1),
		"wrong section":            strings.Replace(valid, `commander.workspaces.catalog`, `commander.other.catalog`, 1),
		"wrong schema":             strings.Replace(valid, `"name":"Personal"`, `"name":""`, 1),
		"newer version":            strings.Replace(valid, `"version":1`, `"version":2`, 1),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := validateWorkspaceMigrationDocument([]byte(raw)); err == nil {
				t.Fatal("invalid document accepted")
			}
		})
	}
	oversized := append([]byte(valid), bytes.Repeat([]byte(" "), argumentdigest.MigrationObjectMaxInput)...)
	if _, err := validateWorkspaceMigrationDocument(oversized); err == nil {
		t.Fatal("oversized envelope accepted")
	}
	// A large unknown envelope field is retained by the format and does not
	// force the unrelated core/section values into the 64 KiB v1 profile.
	large := strings.Replace(valid, `"format":1`, `"opaque":"`+strings.Repeat("x", 1<<20)+`","format":1`, 1)
	if err := argumentdigest.ValidateMigrationObject([]byte(large)); err != nil {
		t.Fatalf("large envelope strict JSON: %v", err)
	}
	if err := scanLegacyTypedObject([]byte(large), argumentdigest.MigrationObjectMaxInput, nil); err != nil {
		t.Fatalf("large envelope keys: %v", err)
	}
	if _, err := validateWorkspaceMigrationDocument([]byte(large)); err != nil {
		t.Fatalf("large envelope rejected: %v", err)
	}
}

func TestLegacyTypedObjectScannerKeepsLargeOpaqueMembers(t *testing.T) {
	large := `{"output":"` + strings.Repeat("x", 1<<20) + `","project_id":"p-1"}`
	var id string
	if err := scanLegacyTypedObject([]byte(large), serviceStateMigrationLimit, func(key string, value json.RawMessage) error {
		if strings.EqualFold(key, "project_id") {
			return json.Unmarshal(value, &id)
		}
		return nil
	}); err != nil || id != "p-1" {
		t.Fatalf("large member: %v", err)
	}
	for _, raw := range []string{`{"project_id":"a","PROJECT_ID":"b"}`, `{"project_id":"a","\u0050ROJECT_ID":"b"}`, `{"\ud800":"a"}`} {
		if err := scanLegacyTypedObject([]byte(raw), serviceStateMigrationLimit, nil); err == nil {
			t.Fatal("ambiguous typed object accepted")
		}
	}
}
