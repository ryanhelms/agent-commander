package plugins

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"agentcommander/internal/contributions"
	pluginapi "agentcommander/plugin-api"
)

func TestOperationsValidateUntrustedSnapshots(t *testing.T) {
	raw, err := os.ReadFile("../../plugin-api/examples/operation-entry/valid/delegate.json")
	if err != nil {
		t.Fatal(err)
	}
	base := string(raw)
	first := strings.Replace(base, "commander.agents.delegate", "acme.work.delegate", 1)
	secondVersion := strings.Replace(first, `"version": 1`, `"version": 2`, 1)
	badReference := strings.Replace(first, `"result_schema": {"type": "object"}`, `"result_schema": {"type": "object", "$ref": "https://example.invalid/schema"}`, 1)
	badReference = strings.Replace(badReference, "acme.work.delegate", "acme.work.bad_reference", 1)
	badDescriptor := strings.Replace(first, `"progress": "operation"`, `"progress": "unknown"`, 1)
	badDescriptor = strings.Replace(badDescriptor, "acme.work.delegate", "acme.work.bad_progress", 1)
	good := strings.Replace(base, "commander.agents.delegate", "acme.other.delegate", 1)
	snapshot := pluginapi.ContributionSnapshot{Contributions: []pluginapi.Contribution{
		entry(OperationPoint, "acme.work", false, first),
		entry(OperationPoint, "acme.work", false, first),
		entry(OperationPoint, "acme.work", false, secondVersion),
		entry(OperationPoint, "acme.work", false, badReference),
		entry(OperationPoint, "acme.work", false, badDescriptor),
		entry(OperationPoint, "acme.work", false, good),
		entry(OperationPoint, "acme.work", false, `{`),
		entry(OperationPoint, "acme.other", false, good),
	}}
	got, problems := Operations(snapshot)
	if len(got) != 2 || got[0].Entry.ID != "acme.work.delegate" || got[0].Entry.Version != 2 || got[1].Entry.ID != "acme.other.delegate" {
		t.Fatalf("unexpected operations %+v; problems %+v", got, problems)
	}
	if len(problems["acme.work"]) != 6 || len(problems["acme.other"]) != 0 {
		t.Fatalf("unexpected problems %+v", problems)
	}
}

func TestOperationsRejectAmbiguousRawJSON(t *testing.T) {
	raw, err := os.ReadFile("../../plugin-api/examples/operation-entry/valid/delegate.json")
	if err != nil {
		t.Fatal(err)
	}
	base := strings.Replace(string(raw), "commander.agents.delegate", "acme.work.delegate", 1)
	cases := []struct {
		name, input string
		valid       bool
	}{
		{"valid", base, true},
		{"duplicate top level", strings.Replace(base, `"version": 1`, `"version": 1, "version": 1`, 1), false},
		{"escaped duplicate", strings.Replace(base, `"version": 1`, `"version": 1, "\u0076ersion": 1`, 1), false},
		{"nested duplicate", strings.Replace(base, `"type": "string"`, `"type": "string", "type": "string"`, 1), false},
		{"duplicate inside array", strings.Replace(base, `"result_schema": {"type": "object"}`, `"result_schema": {"type":"object","allOf":[{"type":"object","type":"object"}]}`, 1), false},
		{"escaped nested duplicate", strings.Replace(base, `"type": "string"`, `"type": "string", "\u0074ype": "string"`, 1), false},
		{"unpaired surrogate", strings.Replace(base, `Delegate an assignment.`, `\ud800`, 1), false},
		{"invalid utf8", strings.Replace(base, `Delegate an assignment.`, string([]byte{0xff}), 1), false},
		{"oversized", base + strings.Repeat(" ", maxManifestBytes), false},
		// The generic JSON layer preserves case-distinct keys. Interpreting
		// schema keyword aliases is a separate schema contract concern.
		{"case-distinct schema keyword", strings.Replace(base, `"type": "string"`, `"type": "string", "Type": "string"`, 1), true},
		{"case-sensitive properties", strings.Replace(base, `"host": {"type": "string", "default": "localhost"}`, `"host": {"type":"string"}, "Host": {"type":"string"}`, 1), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			snapshot := pluginapi.ContributionSnapshot{Contributions: []pluginapi.Contribution{entry(OperationPoint, "acme.work", false, tc.input)}}
			got, problems := Operations(snapshot)
			if (len(got) == 1) != tc.valid || (len(problems["acme.work"]) == 0) != tc.valid {
				t.Fatalf("valid=%t: got %+v problems %+v", tc.valid, got, problems)
			}
		})
	}
}

func TestOperationsSizeLimitAppliesToSystemContributions(t *testing.T) {
	raw, err := os.ReadFile("../../plugin-api/examples/operation-entry/valid/delegate.json")
	if err != nil {
		t.Fatal(err)
	}
	// Programmatic system snapshots are not necessarily sourced from manifests.
	// This limit is deliberately applied to their snapshot values too.
	for _, tc := range []struct {
		name  string
		size  int
		valid bool
	}{{"at limit", maxManifestBytes, true}, {"above limit", maxManifestBytes + 1, false}} {
		t.Run(tc.name, func(t *testing.T) {
			value := string(raw) + strings.Repeat(" ", tc.size-len(raw))
			snapshot := pluginapi.ContributionSnapshot{Contributions: []pluginapi.Contribution{entry(OperationPoint, "commander.agents", true, value)}}
			got, problems := Operations(snapshot)
			if (len(got) == 1) != tc.valid || (len(problems["commander.agents"]) == 0) != tc.valid {
				t.Fatalf("size=%d: got %+v problems %+v", tc.size, got, problems)
			}
		})
	}
}

func TestOperationSnapshotSizeLimitAfterRegistryCompaction(t *testing.T) {
	raw, err := os.ReadFile("../../plugin-api/examples/operation-entry/valid/delegate.json")
	if err != nil {
		t.Fatal(err)
	}
	schema, err := pluginapi.SchemaSource("operation-entry")
	if err != nil {
		t.Fatal(err)
	}
	for _, system := range []bool{false, true} {
		t.Run(map[bool]string{false: "third-party", true: "system"}[system], func(t *testing.T) {
			registry := contributions.New()
			if _, err := registry.Declare(contributions.Owner{ID: "commander.operations", Version: "1", System: true}, []contributions.Point{{ID: OperationPoint, Version: 1, Schema: schema}}); err != nil {
				t.Fatal(err)
			}
			owner := contributions.Owner{ID: "commander.agents", Version: "1", System: system}
			if !system {
				owner.ID = "acme.work"
			}
			base := strings.Replace(string(raw), "commander.agents.delegate", owner.ID+".delegate", 1)
			padded := base + strings.Repeat(" ", maxManifestBytes+1)
			if _, err := registry.Put(owner, map[string][]json.RawMessage{OperationPoint: {json.RawMessage(padded)}}); err != nil {
				t.Fatal(err)
			}
			snapshot := registry.Snapshot()
			if len(snapshot.Contributions) != 1 || len(snapshot.Contributions[0].Value) >= maxManifestBytes {
				t.Fatalf("unexpected compacted snapshot: %+v", snapshot)
			}
			got, problems := Operations(snapshot)
			if len(got) != 1 || len(problems) != 0 {
				t.Fatalf("compacted entry rejected: %+v %+v", got, problems)
			}
			oversized := strings.Replace(base, `"result_schema": {"type": "object"}`, `"result_schema": {"type": "object", "description":"`+strings.Repeat("x", maxManifestBytes)+`"}`, 1)
			if _, err := registry.Put(owner, map[string][]json.RawMessage{OperationPoint: {json.RawMessage(oversized)}}); err != nil {
				t.Fatal(err)
			}
			snapshot = registry.Snapshot()
			if len(snapshot.Contributions) != 1 || len(snapshot.Contributions[0].Value) <= maxManifestBytes {
				t.Fatalf("oversized entry not published: %d", len(snapshot.Contributions))
			}
			got, problems = Operations(snapshot)
			if len(got) != 0 || len(problems[owner.ID]) != 1 || !strings.Contains(problems[owner.ID][0], "oversized") {
				t.Fatalf("oversized snapshot accepted: %+v %+v", got, problems)
			}
		})
	}
}
