package plugins

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"agentcommander.network/hostkit/argumentdigest"
	"agentcommander/internal/contributions"
	"agentcommander/internal/toolregistry"
	pluginapi "agentcommander/plugin-api"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const repositoryFixtureEnv = "REPOSITORY_TEST_PROCESS"
const syntheticUnpairedResult = `{"contract_version":1,"provider_id":"fixture.scm","instance_id":"synthetic","repository_id":"\ud800"}`

// This child is launched only by the disposable test package, without a real
// repository, credential or network request. Its answer is an untrusted claim.
func TestRepositoryProviderFixtureChild(t *testing.T) {
	if os.Getenv(repositoryFixtureEnv) != "enabled" {
		return
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "synthetic-repository", Version: "1"}, nil)
	type input struct {
		Case string `json:"case"`
	}
	mcp.AddTool(server, &mcp.Tool{Name: "resolve", Description: "Return a synthetic observation."}, func(ctx context.Context, req *mcp.CallToolRequest, in input) (*mcp.CallToolResult, any, error) {
		meta, _ := json.Marshal(req.Params.Meta)
		if os.Getenv("REPOSITORY_TEST_UNLISTED") != "" || strings.Contains(string(meta), MetaSettings) || strings.Contains(string(meta), "fixture-path-marker") {
			return nil, nil, errors.New("unexpected fixture metadata")
		}
		switch in.Case {
		case "ok":
			return nil, map[string]any{"contract_version": 1, "provider_id": "fixture.scm", "instance_id": "synthetic", "repository_id": "sample-42"}, nil
		case "error":
			return nil, nil, errors.New("synthetic provider failure")
		case "bad":
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: `{"contract_version":1,"provider_id":"fixture.scm","instance_id":"synthetic","repository_id":"sample-42","extra":true}`}}}, nil, nil
		case "badunicode":
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: syntheticUnpairedResult}}}, nil, nil
		case "big":
			return nil, map[string]any{"contract_version": 1, "provider_id": "fixture.scm", "instance_id": "synthetic", "repository_id": strings.Repeat("x", 1024)}, nil
		case "slow":
			if err := os.WriteFile(filepath.Join(os.Getenv("AGENT_COMMANDER_PLUGIN_DATA"), "fixture-slow-entered"), nil, 0600); err != nil {
				return nil, nil, err
			}
			<-ctx.Done()
			return nil, nil, ctx.Err()
		case "block":
			dir := os.Getenv("AGENT_COMMANDER_PLUGIN_DATA")
			if err := os.WriteFile(filepath.Join(dir, "fixture-entered"), nil, 0600); err != nil {
				return nil, nil, err
			}
			ticker := time.NewTicker(10 * time.Millisecond)
			defer ticker.Stop()
			for {
				if _, err := os.Stat(filepath.Join(dir, "fixture-release")); err == nil {
					break
				}
				select {
				case <-ctx.Done():
					return nil, nil, ctx.Err()
				case <-ticker.C:
				}
			}
			return nil, map[string]any{"contract_version": 1, "provider_id": "fixture.scm", "instance_id": "synthetic", "repository_id": "sample-42"}, nil
		default:
			return nil, nil, errors.New("invalid synthetic request")
		}
	})
	_ = server.Run(context.Background(), &mcp.StdioTransport{})
	os.Exit(0)
}

func TestSupervisedSyntheticRepositoryProvider(t *testing.T) {
	state, project := t.TempDir(), filepath.Join(t.TempDir(), "fixture-path-marker")
	if err := os.Mkdir(project, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv(repositoryFixtureEnv, "enabled")
	t.Setenv("REPOSITORY_TEST_UNLISTED", "synthetic-marker")
	fixture := repositoryFixturePackage(t)
	record, err := Install(context.Background(), state, fixture, InstallOptions{environ: func() []string {
		return []string{repositoryFixtureEnv + "=enabled", "REPOSITORY_TEST_UNLISTED=synthetic-marker"}
	}})
	if err != nil {
		t.Fatal(err)
	}
	host := NewHost(state)
	t.Cleanup(host.Close)
	selection := syntheticProviderSelection{owner: record.ID, version: record.Version, digest: record.Digest, tool: "fixture.scm.resolve", toolVersion: 1}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	observation, err := callSyntheticRepositoryProvider(ctx, host, selection, project, []byte(`{"case":"ok"}`))
	if err != nil || observation.RepositoryID != "sample-42" {
		t.Fatalf("fixture observation: %+v %v", observation, err)
	}
	for name, input := range map[string]string{
		"unknown argument":   `{"case":"ok","extra":true}`,
		"duplicate argument": `{"case":"ok","CASE":"ok"}`,
		"unexpected result":  `{"case":"bad"}`,
		"provider error":     `{"case":"error"}`,
		"invalid unicode":    `{"case":"badunicode"}`,
		"large result":       `{"case":"big"}`,
		"large request":      `{"case":"` + strings.Repeat("x", 1024) + `"}`,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := callSyntheticRepositoryProvider(ctx, host, selection, project, []byte(input))
			if !errors.Is(err, errSyntheticProvider) || strings.Contains(fmt.Sprint(err), "synthetic provider failure") {
				t.Fatalf("fixture should refuse with a sanitized error: %v", err)
			}
			if name == "invalid unicode" && !errors.Is(err, errSyntheticInvalidJSON) {
				t.Fatalf("invalid Unicode did not reach strict result validation: %v", err)
			}
		})
	}
	for name, change := range map[string]func(*syntheticProviderSelection){
		"owner":        func(s *syntheticProviderSelection) { s.owner = "other.scm" },
		"version":      func(s *syntheticProviderSelection) { s.version = "2.0.0" },
		"digest":       func(s *syntheticProviderSelection) { s.digest = "sha256:wrong" },
		"tool":         func(s *syntheticProviderSelection) { s.tool = "fixture.scm.other" },
		"tool version": func(s *syntheticProviderSelection) { s.toolVersion = 2 },
	} {
		t.Run(name, func(t *testing.T) {
			wrong := selection
			change(&wrong)
			if _, err := callSyntheticRepositoryProvider(ctx, host, wrong, project, []byte(`{"case":"ok"}`)); !errors.Is(err, errSyntheticProvider) {
				t.Fatalf("mismatched binding: %v", err)
			}
		})
	}
	set, err := host.Read()
	if err != nil {
		t.Fatal(err)
	}
	duplicate := *set
	duplicate.Records = append(append([]Record(nil), set.Records...), set.Records[0])
	if _, _, err := selectSyntheticRepositoryProvider(host, &duplicate, selection); !errors.Is(err, errSyntheticProvider) {
		t.Fatalf("ambiguous generation: %v", err)
	}
	duplicate = *set
	duplicate.Records = append([]Record(nil), set.Records...)
	duplicate.Records[0].Tools = append(append([]ToolRecord(nil), set.Records[0].Tools...), set.Records[0].Tools[0])
	if _, _, err := selectSyntheticRepositoryProvider(host, &duplicate, selection); !errors.Is(err, errSyntheticProvider) {
		t.Fatalf("ambiguous tool: %v", err)
	}
	duplicate.Records[0].Tools = append([]ToolRecord(nil), set.Records[0].Tools...)
	duplicate.Records[0].Tools[0].MCPTool = "other"
	if _, _, err := selectSyntheticRepositoryProvider(host, &duplicate, selection); !errors.Is(err, errSyntheticProvider) {
		t.Fatalf("mismatched MCP tool: %v", err)
	}
	host.mu.Lock()
	sup := host.supervisors[record.ID+"\x00"+record.Version+"\x00"+record.Digest]
	host.mu.Unlock()
	if sup == nil {
		t.Fatal("fixture supervisor unavailable")
	}
	sup.mu.Lock()
	beforeGeneration := sup.generation
	sup.mu.Unlock()
	callCtx, stop := context.WithCancel(context.Background())
	defer stop()
	result := make(chan error, 1)
	go func() {
		_, err := callSyntheticRepositoryProvider(callCtx, host, selection, project, []byte(`{"case":"slow"}`))
		result <- err
	}()
	entered := filepath.Join(record.DataDir(state), "fixture-slow-entered")
	deadline := time.After(8 * time.Second)
	for {
		if _, err := os.Stat(entered); err == nil {
			break
		}
		select {
		case err := <-result:
			t.Fatalf("fixture ended before cancellation barrier: %v", err)
		case <-deadline:
			t.Fatal("fixture did not enter the slow call")
		case <-time.After(10 * time.Millisecond):
		}
	}
	stop()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled call: %v", err)
		}
	case <-time.After(8 * time.Second):
		t.Fatal("cancelled fixture did not finish")
	}
	if _, err := callSyntheticRepositoryProvider(ctx, host, selection, project, []byte(`{"case":"ok"}`)); err != nil {
		t.Fatalf("call after cancellation: %v", err)
	}
	sup.mu.Lock()
	afterGeneration := sup.generation
	sup.mu.Unlock()
	if afterGeneration <= beforeGeneration {
		t.Fatal("cancelled session was not replaced")
	}
	if _, err := SetEnabled(state, record.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := callSyntheticRepositoryProvider(ctx, host, selection, project, []byte(`{"case":"ok"}`)); !errors.Is(err, errSyntheticProvider) {
		t.Fatalf("withdrawn plugin: %v", err)
	}
}

func TestSyntheticRepositoryProviderRejectsChangedPackage(t *testing.T) {
	state, project := t.TempDir(), t.TempDir()
	t.Setenv(repositoryFixtureEnv, "enabled")
	record, err := Install(context.Background(), state, repositoryFixturePackage(t), InstallOptions{environ: func() []string { return []string{repositoryFixtureEnv + "=enabled"} }})
	if err != nil {
		t.Fatal(err)
	}
	host := NewHost(state)
	t.Cleanup(host.Close)
	selection := syntheticProviderSelection{owner: record.ID, version: record.Version, digest: record.Digest, tool: "fixture.scm.resolve", toolVersion: 1}
	if err := os.WriteFile(filepath.Join(record.Dir(state), "changed"), []byte("synthetic"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := callSyntheticRepositoryProvider(context.Background(), host, selection, project, []byte(`{"case":"ok"}`)); !errors.Is(err, errSyntheticProvider) {
		t.Fatalf("changed package: %v", err)
	}
}

func TestSyntheticRepositoryProviderRejectsWithdrawalDuringCall(t *testing.T) {
	state, project := t.TempDir(), t.TempDir()
	t.Setenv(repositoryFixtureEnv, "enabled")
	record, err := Install(context.Background(), state, repositoryFixturePackage(t), InstallOptions{environ: func() []string { return []string{repositoryFixtureEnv + "=enabled"} }})
	if err != nil {
		t.Fatal(err)
	}
	host := NewHost(state)
	t.Cleanup(host.Close)
	selection := syntheticProviderSelection{owner: record.ID, version: record.Version, digest: record.Digest, tool: "fixture.scm.resolve", toolVersion: 1}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	result := make(chan error, 1)
	go func() {
		_, err := callSyntheticRepositoryProvider(ctx, host, selection, project, []byte(`{"case":"block"}`))
		result <- err
	}()
	entered := filepath.Join(record.DataDir(state), "fixture-entered")
	deadline := time.After(8 * time.Second)
	for {
		if _, err := os.Stat(entered); err == nil {
			break
		}
		select {
		case err := <-result:
			t.Fatalf("fixture ended before barrier: %v", err)
		case <-deadline:
			t.Fatal("fixture did not enter call")
		case <-time.After(10 * time.Millisecond):
		}
	}
	if _, err := SetEnabled(state, record.ID, false); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(record.DataDir(state), "fixture-release"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-result:
		if !errors.Is(err, errSyntheticProvider) {
			t.Fatalf("withdrawn in-flight fixture returned observation: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("in-flight fixture did not finish")
	}
}

type syntheticProviderSelection struct {
	owner, version, digest, tool string
	toolVersion                  int
}

// untrustedRepositoryObservation deliberately cannot be used as a verified
// checkout, attachment, provider credential, or authorization decision.
type untrustedRepositoryObservation struct {
	ContractVersion int    `json:"contract_version"`
	ProviderID      string `json:"provider_id"`
	InstanceID      string `json:"instance_id"`
	RepositoryID    string `json:"repository_id"`
}

var errSyntheticProvider = errors.New("synthetic provider unavailable")
var errSyntheticInvalidJSON = fmt.Errorf("%w: invalid result JSON", errSyntheticProvider)

func TestSyntheticProviderMalformedUnicodeFixture(t *testing.T) {
	raw := []byte(syntheticUnpairedResult)
	if !json.Valid(raw) {
		t.Fatal("fixture must be syntactically valid legacy JSON")
	}
	var legacy untrustedRepositoryObservation
	if err := json.Unmarshal(raw, &legacy); err != nil || legacy.RepositoryID != "\ufffd" {
		t.Fatal("fixture did not exercise legacy Unicode replacement")
	}
	if _, err := argumentdigest.CanonicalV1(raw); err == nil {
		t.Fatal("strict validator accepted unpaired surrogate")
	}
}

func repositoryFixturePackage(t *testing.T) string {
	t.Helper()
	dir := fixturePackage(t, "fixture.scm", nil)
	manifest := map[string]any{
		"schema": 2, "id": "fixture.scm", "version": "1.0.0", "api": "1", "name": "Synthetic SCM",
		"runtime": map[string]any{"command": []string{"bin/server", "-test.run=^TestRepositoryProviderFixtureChild$"}, "env_allow": []string{repositoryFixtureEnv}},
		"contributes": map[string]any{
			"tools":                 []any{map[string]any{"id": "fixture.scm.resolve", "version": 1, "action": "read", "mcp_tool": "resolve"}},
			RepositoryProviderPoint: []any{map[string]any{"contract_version": 1, "id": "fixture.scm", "name": "Synthetic SCM", "capabilities": []string{"resolve_identity"}, "tools": map[string]any{"resolve_identity": map[string]any{"id": "fixture.scm.resolve", "version": 1}}}},
		},
	}
	raw, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ManifestName), raw, 0600); err != nil {
		t.Fatal(err)
	}
	return dir
}

// selectSyntheticRepositoryProvider joins a host read to validated provider
// declarations. This test-only experiment is not a production binding API.
func selectSyntheticRepositoryProvider(h *Host, set *Set, expected syntheticProviderSelection) (Record, ToolRecord, error) {
	if h == nil || set == nil {
		return Record{}, ToolRecord{}, errSyntheticProvider
	}
	var records []Record
	for _, record := range set.Records {
		if record.ID == expected.owner {
			records = append(records, record)
		}
	}
	if len(records) != 1 || set.Refused(expected.owner) {
		return Record{}, ToolRecord{}, errSyntheticProvider
	}
	record := records[0]
	if record.Disabled || record.Version != expected.version || record.Digest != expected.digest || record.check(h.stateDir) != nil {
		return Record{}, ToolRecord{}, errSyntheticProvider
	}
	registry := contributions.New()
	schema, err := pluginapi.SchemaSource("repository-provider")
	if err != nil {
		return Record{}, ToolRecord{}, errSyntheticProvider
	}
	if _, err := registry.Declare(contributions.Owner{ID: "commander.repositories", Version: "1", System: true}, []contributions.Point{{ID: RepositoryProviderPoint, Version: 1, Schema: schema}}); err != nil {
		return Record{}, ToolRecord{}, errSyntheticProvider
	}
	values, err := record.Contributions(h.stateDir)
	if err != nil {
		return Record{}, ToolRecord{}, errSyntheticProvider
	}
	if _, err := registry.Put(contributions.Owner{ID: record.ID, Version: record.Version}, values); err != nil {
		return Record{}, ToolRecord{}, errSyntheticProvider
	}
	providers, problems := RepositoryProviders(registry.Snapshot())
	if len(problems) != 0 || len(providers) != 1 || providers[0].Owner != expected.owner || providers[0].OwnerVersion != expected.version || providers[0].Entry.ID != expected.owner || providers[0].Entry.Tools == nil {
		return Record{}, ToolRecord{}, errSyntheticProvider
	}
	binding := providers[0].Entry.Tools.ResolveIdentity
	if binding.ID != expected.tool || binding.Version != expected.toolVersion {
		return Record{}, ToolRecord{}, errSyntheticProvider
	}
	var tools []ToolRecord
	for _, tool := range record.Tools {
		if tool.ID == expected.tool && tool.Version == expected.toolVersion {
			tools = append(tools, tool)
		}
	}
	if len(tools) != 1 || tools[0].toolAction() != toolregistry.Read {
		return Record{}, ToolRecord{}, errSyntheticProvider
	}
	var declared []pluginapi.Tool
	if record.Contributes != nil {
		for _, tool := range record.Contributes.Tools {
			if tool.ID == expected.tool && tool.Version == expected.toolVersion {
				declared = append(declared, tool)
			}
		}
	}
	if len(declared) != 1 || declared[0].Action != pluginapi.ToolActionRead || declared[0].MCPTool != tools[0].MCPTool {
		return Record{}, ToolRecord{}, errSyntheticProvider
	}
	return record, tools[0], nil
}

func callSyntheticRepositoryProvider(ctx context.Context, h *Host, expected syntheticProviderSelection, project string, input []byte) (untrustedRepositoryObservation, error) {
	var none untrustedRepositoryObservation
	if ctx == nil || len(input) > 1024 {
		return none, errSyntheticProvider
	}
	if _, err := argumentdigest.CanonicalV1(input); err != nil {
		return none, errSyntheticProvider
	}
	var request struct {
		Case string `json:"case"`
	}
	decoder := json.NewDecoder(bytes.NewReader(input))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil || request.Case != "ok" && request.Case != "bad" && request.Case != "badunicode" && request.Case != "big" && request.Case != "error" && request.Case != "slow" && request.Case != "block" {
		return none, errSyntheticProvider
	}
	set, err := h.Read()
	if err != nil {
		return none, errSyntheticProvider
	}
	record, frozen, err := selectSyntheticRepositoryProvider(h, set, expected)
	if err != nil {
		return none, err
	}
	grants, err := json.Marshal(map[string]any{"projects": []any{map[string]any{"path": project, "tools": map[string]any{expected.tool: expected.toolVersion}}}})
	if err != nil {
		return none, errSyntheticProvider
	}
	registry, err := toolregistry.LoadSnapshot(grants, set.Tools...)
	if err != nil {
		return none, errSyntheticProvider
	}
	t, ok := registry.Project(project).Lookup(expected.tool, expected.toolVersion)
	if !ok {
		return none, errSyntheticProvider
	}
	args, err := t.Arguments(input)
	if err != nil {
		return none, errSyntheticProvider
	}
	// No path, token, grant settings or real caller metadata is passed.
	raw, err := t.Run(ctx, toolregistry.Scope{}, args)
	if err != nil {
		if ctx.Err() != nil {
			return none, ctx.Err()
		}
		return none, errSyntheticProvider
	}
	if len(raw) > 1024 {
		return none, errSyntheticProvider
	}
	if _, err := argumentdigest.CanonicalV1(raw); err != nil {
		return none, errSyntheticInvalidJSON
	}
	var observation untrustedRepositoryObservation
	decoder = json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&observation); err != nil || observation.ContractVersion != 1 || observation.ProviderID != expected.owner || observation.InstanceID != "synthetic" || observation.RepositoryID != "sample-42" {
		return none, errSyntheticProvider
	}
	current, err := h.Read()
	if err != nil {
		return none, errSyntheticProvider
	}
	currentRecord, currentTool, err := selectSyntheticRepositoryProvider(h, current, expected)
	if err != nil || !reflect.DeepEqual(record, currentRecord) || !reflect.DeepEqual(frozen, currentTool) {
		return none, errSyntheticProvider
	}
	return observation, nil
}
