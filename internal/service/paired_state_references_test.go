package service

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

func TestPairedStageReportsCapturedReferences(t *testing.T) {
	core := []byte(`{"projects":[{"id":"p-1","workspace_id":"ws-1"}],"runs":[{"id":"r-1","project_id":"p-1"}],"personal_workspace":{"id":"stale","name":"Old"}}`)
	source := &pairedTestSource{core: core, coreExists: true, section: []byte(pairedTestSection), sectionExists: true}
	store := &credentialTestStore{}
	status, err := stageLegacyStatePair(store, source)
	if err != nil || status.CrossReferences != LegacyCrossReferencesResolved {
		t.Fatalf("stage: %+v %v", status, err)
	}
	frame, err := encodeLegacyStatePair(core, source.section, true)
	if err != nil || !bytes.Equal(frame, store.value) {
		t.Fatal("classification changed captured bytes")
	}
	status, err = inspectLegacyStatePair(store, source)
	if err != nil || status.CrossReferences != LegacyCrossReferencesResolved {
		t.Fatalf("inspect: %+v %v", status, err)
	}
}

func TestClassifyLegacyReferences(t *testing.T) {
	workspace := &workspaceDocument{Personal: &LocalWorkspace{ID: "ws-1", Name: "Personal"}, WorkspaceRoots: map[string]map[string]string{"ws-1": {"host": "/work"}}, ProjectRoots: map[string]map[string]string{"p-1": {"other": "relative"}}}
	valid := `{"projects":[{"id":"p-1","workspace_id":"ws-1"}],"runs":[{"id":"r-1","project_id":"p-1"}]}`
	for _, tc := range []struct {
		name, raw, want string
		ws              *workspaceDocument
	}{
		{"resolved", valid, LegacyCrossReferencesResolved, workspace},
		{"stale core mirror", strings.Replace(valid, `"projects":`, `"personal_workspace":{"id":"old","name":"Old"},"workspace_roots":{"old":{}},"projects":`, 1), LegacyCrossReferencesResolved, workspace},
		{"missing section", valid, LegacyCrossReferencesUnavailable, nil},
		{"empty arrays", `{"projects":null,"runs":[]}`, LegacyCrossReferencesResolved, &workspaceDocument{Personal: workspace.Personal}},
		{"blank project workspace", strings.Replace(valid, `"workspace_id":"ws-1"`, `"workspace_id":""`, 1), LegacyCrossReferencesLegacy, workspace},
		{"missing project workspace", strings.Replace(valid, `,"workspace_id":"ws-1"`, ``, 1), LegacyCrossReferencesLegacy, workspace},
		{"missing project id", strings.Replace(valid, `"id":"p-1"`, `"id":""`, 1), LegacyCrossReferencesInconsistent, workspace},
		{"missing run id", strings.Replace(valid, `"id":"r-1"`, `"id":""`, 1), LegacyCrossReferencesLegacy, workspace},
		{"missing run project", strings.Replace(valid, `,"project_id":"p-1"`, ``, 1), LegacyCrossReferencesLegacy, workspace},
		{"null identity", strings.Replace(valid, `"project_id":"p-1"`, `"project_id":null`, 1), LegacyCrossReferencesUnavailable, workspace},
		{"typed alias", strings.Replace(valid, `"id":"p-1"`, `"id":"p-1","ID":"p-1"`, 1), LegacyCrossReferencesUnavailable, workspace},
		{"escaped alias", strings.Replace(valid, `"id":"p-1"`, `"id":"p-1","\u0049D":"p-1"`, 1), LegacyCrossReferencesUnavailable, workspace},
		{"bad identity unicode", strings.Replace(valid, `"project_id":"p-1"`, `"project_id":"\ud800"`, 1), LegacyCrossReferencesUnavailable, workspace},
		{"duplicate project", `{"projects":[{"id":"p-1","workspace_id":"ws-1"},{"id":"p-1","workspace_id":"ws-1"}],"runs":[]}`, LegacyCrossReferencesInconsistent, workspace},
		{"duplicate run", `{"projects":[{"id":"p-1","workspace_id":"ws-1"}],"runs":[{"id":"r","project_id":"p-1"},{"id":"r","project_id":"p-1"}]}`, LegacyCrossReferencesInconsistent, workspace},
		{"foreign workspace", strings.Replace(valid, `"workspace_id":"ws-1"`, `"workspace_id":"ws-2"`, 1), LegacyCrossReferencesInconsistent, workspace},
		{"orphan run", strings.Replace(valid, `"project_id":"p-1"`, `"project_id":"missing"`, 1), LegacyCrossReferencesInconsistent, workspace},
		{"orphan project root", strings.Replace(valid, `"id":"p-1"`, `"id":"p-2"`, 1), LegacyCrossReferencesInconsistent, workspace},
		{"orphan workspace root", valid, LegacyCrossReferencesInconsistent, &workspaceDocument{Personal: workspace.Personal, WorkspaceRoots: map[string]map[string]string{"ws-2": {}}}},
		{"ambiguous supersedes inconsistency", strings.Replace(strings.Replace(valid, `"workspace_id":"ws-1"`, `"workspace_id":"ws-2"`, 1), `"id":"r-1"`, `"id":"r-1","ID":"r-1"`, 1), LegacyCrossReferencesUnavailable, workspace},
		{"inconsistency supersedes legacy", strings.Replace(strings.Replace(valid, `"workspace_id":"ws-1"`, `"workspace_id":"ws-2"`, 1), `"id":"r-1"`, `"id":""`, 1), LegacyCrossReferencesInconsistent, workspace},
		{"case distinct identity", `{"projects":[{"id":"p-1","workspace_id":"ws-1"},{"id":"P-1","workspace_id":"ws-1"}],"runs":[{"id":"r","project_id":"P-1"}]}`, LegacyCrossReferencesResolved, workspace},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := classifyLegacyReferences([]byte(tc.raw), tc.ws); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestClassifyLegacyReferencesKeepsOpaquePayload(t *testing.T) {
	workspace := &workspaceDocument{Personal: &LocalWorkspace{ID: "ws-1", Name: "Personal"}}
	raw := `{"projects":[{"id":"p-1","workspace_id":"ws-1"}],"runs":[{"id":"r-1","project_id":"p-1","output":"` + strings.Repeat("x", 1<<20) + `","opaque":{"Readme":1,"README":2}}]}`
	if got := classifyLegacyReferences([]byte(raw), workspace); got != LegacyCrossReferencesResolved {
		t.Fatalf("large opaque body: %s", got)
	}
}

func TestClassifyLegacyReferencesBounds(t *testing.T) {
	workspace := &workspaceDocument{Personal: &LocalWorkspace{ID: "ws-1", Name: "Personal"}}
	var records strings.Builder
	records.WriteString(`{"runs":[`)
	for i := 0; i <= legacyReferenceMaxRecords; i++ {
		if i != 0 {
			records.WriteByte(',')
		}
		records.WriteString(`{}`)
	}
	records.WriteString(`]}`)
	if got := classifyLegacyReferences([]byte(records.String()), workspace); got != LegacyCrossReferencesUnavailable {
		t.Fatalf("record budget: %s", got)
	}
	var keys strings.Builder
	keys.WriteString(`{"runs":[`)
	for i := 0; i < 40; i++ {
		if i != 0 {
			keys.WriteByte(',')
		}
		keys.WriteByte('{')
		for j := 0; j < 450; j++ {
			if j != 0 {
				keys.WriteByte(',')
			}
			fmt.Fprintf(&keys, `"x%d":null`, j)
		}
		keys.WriteByte('}')
	}
	keys.WriteString(`]}`)
	if got := classifyLegacyReferences([]byte(keys.String()), workspace); got != LegacyCrossReferencesUnavailable {
		t.Fatalf("key budget: %s", got)
	}
	longKey := `{"runs":[{"` + strings.Repeat("a", legacyReferenceMaxKeyBytes) + `":null}]}`
	if got := classifyLegacyReferences([]byte(longKey), workspace); got != LegacyCrossReferencesUnavailable {
		t.Fatalf("key size: %s", got)
	}
	longID := `{"projects":[{"id":"` + strings.Repeat("a", legacyReferenceMaxIdentityBytes) + `"}]}`
	if got := classifyLegacyReferences([]byte(longID), workspace); got != LegacyCrossReferencesUnavailable {
		t.Fatalf("identity size: %s", got)
	}
}
