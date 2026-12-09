package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestScopedListResponseValidation(t *testing.T) {
	const project = "p-λ-private"
	const workspace = "w-東京-private"
	for _, tc := range []struct {
		name, raw, collection, selector, expected string
		valid                                     bool
	}{
		{"runs match", `{"applied_filter":{"project_id":"p-λ-private"},"runs":[{"id":"r-one","project_id":"p-λ-private"},{"id":"r-two","project_id":"p-λ-private"}]}`, "runs", "project_id", project, true},
		{"runs empty", `{"applied_filter":{"project_id":"p-λ-private"},"runs":[]}`, "runs", "project_id", project, true},
		{"projects match", `{"applied_filter":{"workspace_id":"w-東京-private"},"projects":[{"id":"p-one","workspace_id":"w-東京-private"}]}`, "projects", "workspace_id", workspace, true},
		{"projects empty", `{"applied_filter":{"workspace_id":"w-東京-private"},"projects":[]}`, "projects", "workspace_id", workspace, true},
		{"literal replacement character", `{"applied_filter":{"project_id":"p-�"},"runs":[{"project_id":"p-�"}]}`, "runs", "project_id", "p-�", true},
		{"wrong run", `{"applied_filter":{"project_id":"p-λ-private"},"runs":[{"project_id":"other-secret"}]}`, "runs", "project_id", project, false},
		{"mixed runs", `{"applied_filter":{"project_id":"p-λ-private"},"runs":[{"project_id":"p-λ-private"},{"project_id":"other-secret"}]}`, "runs", "project_id", project, false},
		{"missing row id", `{"applied_filter":{"project_id":"p-λ-private"},"runs":[{"id":"legacy"}]}`, "runs", "project_id", project, false},
		{"null row id", `{"applied_filter":{"project_id":"p-λ-private"},"runs":[{"project_id":null}]}`, "runs", "project_id", project, false},
		{"non-string row id", `{"applied_filter":{"project_id":"p-λ-private"},"runs":[{"project_id":3}]}`, "runs", "project_id", project, false},
		{"null row", `{"applied_filter":{"project_id":"p-λ-private"},"runs":[null]}`, "runs", "project_id", project, false},
		{"scalar row", `{"applied_filter":{"project_id":"p-λ-private"},"runs":["p-λ-private"]}`, "runs", "project_id", project, false},
		{"null collection", `{"applied_filter":{"project_id":"p-λ-private"},"runs":null}`, "runs", "project_id", project, false},
		{"missing collection", `{"applied_filter":{"project_id":"p-λ-private"}}`, "runs", "project_id", project, false},
		{"object collection", `{"applied_filter":{"project_id":"p-λ-private"},"runs":{}}`, "runs", "project_id", project, false},
		{"malformed json", `{"applied_filter":`, "runs", "project_id", project, false},
		{"trailing json", `{"applied_filter":{"project_id":"p-λ-private"},"runs":[]} {}`, "runs", "project_id", project, false},
		{"invalid utf8", string(append([]byte(`{"applied_filter":{"project_id":"p-λ-private"},"runs":[{"project_id":"`), 0xff, '"', '}', ']', '}')), "runs", "project_id", project, false},
		{"unpaired surrogate", `{"applied_filter":{"project_id":"p-λ-private"},"runs":[{"project_id":"\ud800"}]}`, "runs", "project_id", project, false},
		{"duplicate collection", `{"applied_filter":{"project_id":"p-λ-private"},"runs":[],"runs":[{"project_id":"other-secret"}]}`, "runs", "project_id", project, false},
		{"case alias collection", `{"applied_filter":{"project_id":"p-λ-private"},"runs":[],"RUNS":[{"project_id":"other-secret"}]}`, "runs", "project_id", project, false},
		{"collection alias only", `{"applied_filter":{"project_id":"p-λ-private"},"RUNS":[]}`, "runs", "project_id", project, false},
		{"duplicate unrelated nested field", `{"applied_filter":{"project_id":"p-λ-private"},"runs":[],"other":{"x":1,"x":2}}`, "runs", "project_id", project, false},
		{"duplicate selector", `{"applied_filter":{"project_id":"p-λ-private"},"runs":[{"project_id":"p-λ-private","project_id":"other-secret"}]}`, "runs", "project_id", project, false},
		{"case alias selector", `{"applied_filter":{"project_id":"p-λ-private"},"runs":[{"project_id":"p-λ-private","PROJECT_ID":"other-secret"}]}`, "runs", "project_id", project, false},
		{"selector alias only", `{"applied_filter":{"project_id":"p-λ-private"},"runs":[{"PROJECT_ID":"p-λ-private"}]}`, "runs", "project_id", project, false},
		{"escaped duplicate selector", `{"applied_filter":{"project_id":"p-λ-private"},"runs":[{"project_id":"p-λ-private","project\u005fid":"other-secret"}]}`, "runs", "project_id", project, false},
		{"old run response empty", `{"runs":[]}`, "runs", "project_id", project, false},
		{"old run response matches", `{"runs":[{"id":"r-old","project_id":"p-λ-private"}]}`, "runs", "project_id", project, false},
		{"old run response no project", `{"runs":[{"id":"r-old","project":"/old/path"}]}`, "runs", "project_id", project, false},
		{"old project response empty", `{"projects":[]}`, "projects", "workspace_id", workspace, false},
		{"old project response matches", `{"projects":[{"id":"p-old","workspace_id":"w-東京-private"}]}`, "projects", "workspace_id", workspace, false},
		{"old project response no workspace", `{"projects":[{"id":"p-old","path":"/old/path"}]}`, "projects", "workspace_id", workspace, false},
		{"null acknowledgment", `{"applied_filter":null,"runs":[]}`, "runs", "project_id", project, false},
		{"empty acknowledgment", `{"applied_filter":{},"runs":[]}`, "runs", "project_id", project, false},
		{"wrong acknowledgment", `{"applied_filter":{"project_id":"other-secret"},"runs":[]}`, "runs", "project_id", project, false},
		{"null acknowledgment selector", `{"applied_filter":{"project_id":null},"runs":[]}`, "runs", "project_id", project, false},
		{"extra acknowledgment field", `{"applied_filter":{"project_id":"p-λ-private","other":"other-secret"},"runs":[]}`, "runs", "project_id", project, false},
		{"acknowledgment selector alias", `{"applied_filter":{"PROJECT_ID":"p-λ-private"},"runs":[]}`, "runs", "project_id", project, false},
		{"duplicate acknowledgment selector", `{"applied_filter":{"project_id":"p-λ-private","project_id":"p-λ-private"},"runs":[]}`, "runs", "project_id", project, false},
		{"case duplicate acknowledgment selector", `{"applied_filter":{"project_id":"p-λ-private","PROJECT_ID":"p-λ-private"},"runs":[]}`, "runs", "project_id", project, false},
		{"acknowledgment alias", `{"APPLIED_FILTER":{"project_id":"p-λ-private"},"runs":[]}`, "runs", "project_id", project, false},
		{"duplicate acknowledgment", `{"applied_filter":{"project_id":"p-λ-private"},"applied_filter":{"project_id":"p-λ-private"},"runs":[]}`, "runs", "project_id", project, false},
		{"case duplicate acknowledgment", `{"applied_filter":{"project_id":"p-λ-private"},"APPLIED_FILTER":{"project_id":"p-λ-private"},"runs":[]}`, "runs", "project_id", project, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := validateScopedListResponse(json.RawMessage(tc.raw), tc.collection, tc.selector, tc.expected)
			if tc.valid {
				if err != nil {
					t.Fatalf("valid response rejected: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatal("invalid response accepted")
			}
			if strings.Contains(err.Error(), tc.expected) || strings.Contains(err.Error(), "other-secret") || strings.Contains(err.Error(), "/old/path") {
				t.Fatal("validation error exposed response or selector data")
			}
		})
	}
}

func TestScopedListResponseCommandIntegration(t *testing.T) {
	for _, tc := range []struct {
		name              string
		cmd               command
		args              []string
		good, bad, legacy string
	}{
		{"filtered runs", listCommand, []string{"list", "--project", "p-λ"}, "  {\"applied_filter\":{\"project_id\":\"p-λ\"},\"runs\":[{\"project_id\":\"p-λ\",\"id\":\"r-1\"}]}\n", `{"applied_filter":{"project_id":"p-λ"},"runs":[{"project_id":"other-secret"}]}`, `{"runs":[{"id":"legacy","project":"/legacy"}]}`},
		{"filtered projects", projectCommand, []string{"project", "list", "--workspace", "w-東京"}, "  {\"applied_filter\":{\"workspace_id\":\"w-東京\"},\"projects\":[{\"workspace_id\":\"w-東京\",\"id\":\"p-1\"}]}\n", `{"applied_filter":{"workspace_id":"w-東京"},"projects":[{"workspace_id":"other-secret"}]}`, `{"projects":[{"id":"legacy","path":"/legacy"}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			call, err := tc.cmd.call(tc.args)
			if err != nil || call.validateResponse == nil {
				t.Fatalf("filtered command lacks its response validator: %v", err)
			}
			raw := json.RawMessage(tc.good)
			got, err := validateCallResponse(call, raw, nil)
			if err != nil || !bytes.Equal(got, raw) {
				t.Fatalf("valid response was rejected or changed: %v", err)
			}
			for _, invalid := range []string{tc.bad, tc.legacy} {
				got, err := validateCallResponse(call, json.RawMessage(invalid), nil)
				if got != nil || err == nil || strings.Contains(err.Error(), "other-secret") || strings.Contains(err.Error(), "/legacy") {
					t.Fatal("unsafe response was not withheld with a sanitized error")
				}
			}
			transport := errors.New("synthetic transport failure")
			got, err = validateCallResponse(call, raw, transport)
			if got != nil || err != transport {
				t.Fatal("transport error was changed or response was returned")
			}
		})
	}
}

func TestScopedListResponseUnfilteredUnchanged(t *testing.T) {
	for _, tc := range []struct {
		name string
		cmd  command
		args []string
		raw  string
	}{
		{"runs", listCommand, []string{"list"}, `{"runs":[{"id":"old-run","project":"/legacy"}]}`},
		{"projects", projectCommand, []string{"project", "list"}, `{"projects":[{"id":"old-project","path":"/legacy"}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			call, err := tc.cmd.call(tc.args)
			if err != nil || call.validateResponse != nil {
				t.Fatalf("unfiltered command changed: %v", err)
			}
			raw := json.RawMessage(tc.raw)
			got, err := validateCallResponse(call, raw, nil)
			if err != nil || !bytes.Equal(got, raw) {
				t.Fatalf("unfiltered response changed: %v", err)
			}
		})
	}
}

func TestScopedListResponseLargeBounds(t *testing.T) {
	const prefix = `{"applied_filter":{"project_id":"p-λ"},"runs":[{"project_id":"p-λ","metadata":{"values":[true,null,1.200],"payload":"`
	const suffix = `"}}]}`
	makeResponse := func(size int) json.RawMessage {
		return json.RawMessage(prefix + strings.Repeat("x", size-len(prefix)-len(suffix)) + suffix)
	}
	call, err := listCommand.call([]string{"list", "--project", "p-λ"})
	if err != nil || call.validateResponse == nil {
		t.Fatalf("filtered command lacks its response validator: %v", err)
	}
	for _, size := range []int{70 << 10, 16 << 20} {
		raw := makeResponse(size)
		got, err := validateCallResponse(call, raw, nil)
		if err != nil || !bytes.Equal(got, raw) {
			t.Fatalf("valid %d-byte response was rejected or rewritten: %v", size, err)
		}
	}
	raw := makeResponse((16 << 20) + 1)
	got, err := validateCallResponse(call, raw, nil)
	if got != nil || err == nil || strings.Contains(err.Error(), "p-λ") {
		t.Fatal("response exceeding the 16 MiB bound was not rejected safely")
	}
}
