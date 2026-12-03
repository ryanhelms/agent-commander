package workspaceoperations

import (
	"encoding/json"
	"net/http"
	"testing"
)

func TestRootRequestUnicodeInMemory(t *testing.T) {
	invalid := "/work/" + string([]byte{0xff})
	if _, _, _, err := RootRequest(Project, "project", "host", &invalid); err == nil {
		t.Fatal("accepted invalid UTF-8 root")
	}
	valid := "/work/\ufffd/\U0001f680"
	method, path, body, err := RootRequest(Project, "project", "host", &valid)
	if err != nil || method != http.MethodPost || path != "/v1/projects/project/roots/host" {
		t.Fatalf("valid root request: %q %q %v", method, path, err)
	}
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]string
	if err := json.Unmarshal(raw, &decoded); err != nil || decoded["root"] != valid {
		t.Fatal("valid Unicode root did not round trip")
	}
	empty := ""
	method, _, body, err = RootRequest(Workspace, "workspace", "host", &empty)
	if err != nil || method != http.MethodPost || body.(map[string]string)["root"] != "" {
		t.Fatal("explicit empty root did not select a clear")
	}
	method, _, body, err = RootRequest(Workspace, "workspace", "host", nil)
	if err != nil || method != http.MethodGet || body != nil {
		t.Fatal("omitted root did not select a read")
	}
}
