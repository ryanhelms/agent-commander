package service

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestLexicalWorkingRootResolution(t *testing.T) {
	for _, tc := range []struct {
		name, host, base, override string
		want                       workingRoot
	}{
		{"empty", "host-a", "", "", workingRoot{Host: "host-a", Source: "inherited"}},
		{"inherited", "host-a", "/work", "", workingRoot{Host: "host-a", ResolvedRoot: "/work", Source: "inherited", Resolved: true}},
		{"relative override", "host-a", "/work", "child", workingRoot{Host: "host-a", ConfiguredRoot: "child", ResolvedRoot: "/work/child", Source: "overridden", Resolved: true}},
		{"absolute override", "host-b", "/work", "/other", workingRoot{Host: "host-b", ConfiguredRoot: "/other", ResolvedRoot: "/other", Source: "overridden", Resolved: true}},
		{"relative without base", "host-c", "", "child", workingRoot{Host: "host-c", ConfiguredRoot: "child", Source: "overridden"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := resolveProjectWorkingRoot(tc.host, tc.base, tc.override); got != tc.want {
				t.Fatalf("root = %+v, want %+v", got, tc.want)
			}
		})
	}
	if got := resolveWorkspaceWorkingRoot("host-a", "/work"); got != (workingRoot{Host: "host-a", ConfiguredRoot: "/work", ResolvedRoot: "/work", Source: "workspace", Resolved: true}) {
		t.Fatalf("workspace = %+v", got)
	}
}

func TestNormalizeWorkingRoot(t *testing.T) {
	for _, tc := range []struct {
		value    string
		absolute bool
		want     string
		valid    bool
	}{
		{"", true, "", true},
		{"/work/a/../b", true, "/work/b", true},
		{"child/../project", false, "project", true},
		{"/absolute", false, "/absolute", true},
		{" ", false, "", false},
		{"relative", true, "", false},
		{"../outside", false, "", false},
		{"a/../../outside", false, "", false},
		{"a\x00b", false, "", false},
	} {
		got, err := normalizeWorkingRoot(tc.value, tc.absolute)
		if (err == nil) != tc.valid || got != tc.want {
			t.Errorf("%q absolute=%t: got %q, %v", tc.value, tc.absolute, got, err)
		}
	}
}

func TestWorkingRootChangesDoNotWriteCheckoutOrChangeLaunch(t *testing.T) {
	f := newFixture(t)
	checkout, root := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(checkout, "keep"), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	beforeCheckout, err := os.ReadDir(checkout)
	if err != nil {
		t.Fatal(err)
	}
	beforeRoot, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	var project Project
	if err := json.Unmarshal(f.call(http.MethodPost, "/v1/projects", "", map[string]string{"path": checkout}, http.StatusCreated, ""), &project); err != nil {
		t.Fatal(err)
	}
	workspacePath := "/v1/workspaces/" + project.WorkspaceID + "/roots/"
	projectPath := "/v1/projects/" + project.ID + "/roots/"
	f.call(http.MethodPost, workspacePath+"host-a", "", map[string]string{"root": root}, http.StatusOK, "")
	f.call(http.MethodPost, projectPath+"host-a", "", map[string]string{"root": "child"}, http.StatusOK, "")
	f.call(http.MethodPost, projectPath+"host-b", "", map[string]string{"root": "nested"}, http.StatusOK, "")
	f.call(http.MethodPost, projectPath+"host-a", "", map[string]string{"root": "../escape"}, http.StatusBadRequest, "")
	f.call(http.MethodGet, projectPath+"bad+host", "", nil, http.StatusBadRequest, "")
	var other workingRoot
	if err := json.Unmarshal(f.call(http.MethodGet, projectPath+"host-b", "", nil, http.StatusOK, ""), &other); err != nil || other.Host != "host-b" || other.Resolved || other.Source != "overridden" {
		t.Fatalf("other host: %+v, %v", other, err)
	}
	f.call(http.MethodPost, "/v1/runs", "", map[string]string{"project_id": project.ID, "task": "test"}, http.StatusCreated, "")
	if spec := f.launched(); spec.Path != project.Path {
		t.Fatal("working root changed the existing run launch path")
	}
	afterCheckout, err := os.ReadDir(checkout)
	if err != nil {
		t.Fatal(err)
	}
	afterRoot, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	entryNames := func(entries []os.DirEntry) []string {
		var names []string
		for _, entry := range entries {
			names = append(names, entry.Name())
		}
		return names
	}
	if !reflect.DeepEqual(entryNames(beforeCheckout), entryNames(afterCheckout)) || !reflect.DeepEqual(entryNames(beforeRoot), entryNames(afterRoot)) {
		t.Fatal("root operations or run wrote into a checkout/root")
	}
	if content, err := os.ReadFile(filepath.Join(checkout, "keep")); err != nil || string(content) != "fixture" {
		t.Fatal("root operations changed existing checkout content")
	}
}
