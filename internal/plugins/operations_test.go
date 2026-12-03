package plugins

import (
	"os"
	"strings"
	"testing"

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
