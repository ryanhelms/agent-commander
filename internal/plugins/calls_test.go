package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	pluginapi "agentcommander/plugin-api"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
)

// callPackage writes a schema 2 plugin that serves pluginfixture.ServeCalls
// and declares every fixture method.
func callPackage(t *testing.T, id string, requires map[string]string, mutate func(map[string]any)) string {
	t.Helper()
	dir := t.TempDir()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	in, err := os.Open(self)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	if err := os.Mkdir(filepath.Join(dir, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	out, err := os.OpenFile(filepath.Join(dir, "bin", "server"), os.O_CREATE|os.O_WRONLY, 0o755)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(out, in); err != nil {
		t.Fatal(err)
	}
	out.Close()
	var methods []any
	for _, verb := range []string{"echo", "bounce", "fresh", "big", "slow", "fail", "extensions"} {
		methods = append(methods, map[string]any{"name": id + "." + verb})
	}
	manifest := map[string]any{
		"schema": 2, "id": id, "version": "1.2.0", "api": "1", "name": "Calls",
		"runtime":          map[string]any{"command": []string{"bin/server"}, "env_allow": []string{fixtureMode}},
		"methods":          methods,
		"extension_points": []any{map[string]any{"id": id + ".providers", "version": 1, "schema": map[string]any{"type": "object"}}},
	}
	if requires != nil {
		manifest["requires"] = map[string]any{"plugins": requires}
	}
	if mutate != nil {
		mutate(manifest)
	}
	raw, _ := json.MarshalIndent(manifest, "", "  ")
	if err := os.WriteFile(filepath.Join(dir, ManifestName), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// callHost installs acme.auth and acme.jira, which require each other, and
// acme.rogue, which requires neither, then reads them into one host.
func callHost(t *testing.T) (*Host, map[string]Record) {
	t.Helper()
	state := t.TempDir()
	t.Setenv(fixtureMode, "calls")
	env := func() []string { return append(os.Environ(), fixtureMode+"=calls") }
	for id, requires := range map[string]map[string]string{
		"acme.auth":  {"acme.jira": "*"},
		"acme.jira":  {"acme.auth": "^1.0"},
		"acme.rogue": nil,
	} {
		if _, err := Install(context.Background(), state, callPackage(t, id, requires, nil), InstallOptions{environ: env}); err != nil {
			t.Fatalf("install %s: %v", id, err)
		}
	}
	host := NewHost(state)
	host.logf = func(string, ...any) {}
	t.Cleanup(host.Close)
	set, err := host.Read()
	if err != nil || len(set.Problems) != 0 {
		t.Fatalf("read: %v %+v", err, set.Problems)
	}
	records := map[string]Record{}
	for _, r := range set.Records {
		records[r.ID] = r
	}
	return host, records
}

func callAs(t *testing.T, h *Host, from Record, request string) (map[string]any, *jsonrpc.Error) {
	t.Helper()
	raw, err := h.routeCall(context.Background(), from, json.RawMessage(request))
	if err != nil {
		var wire *jsonrpc.Error
		if !errors.As(err, &wire) {
			t.Fatalf("not a JSON-RPC error: %v", err)
		}
		return nil, wire
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("result %s: %v", raw, err)
	}
	return out, nil
}

// A call reaches the plugin that declared the method, and the callee learns
// the caller from the host, never from the caller's params.
func TestHostRoutesACallToTheDeclaringPlugin(t *testing.T) {
	h, records := callHost(t)
	out, refused := callAs(t, h, records["acme.jira"], `{"method":"acme.auth.echo","params":{"issue":"AC-1"}}`)
	if refused != nil {
		t.Fatal(refused)
	}
	caller, _ := out["caller"].(map[string]any)
	if caller["id"] != "acme.jira" || caller["version"] != "1.2.0" || out["depth"] != 1.0 || !strings.HasPrefix(out["call"].(string), "call-") {
		t.Fatalf("echo %+v", out)
	}
	if p, _ := out["params"].(map[string]any); p["issue"] != "AC-1" {
		t.Fatalf("params %+v", out["params"])
	}
	// A nested call travels over the callee's own pipe, so the host names
	// the callee as its caller.
	out, refused = callAs(t, h, records["acme.jira"], `{"method":"acme.auth.bounce","params":{"targets":["acme.jira.echo"]}}`)
	if refused != nil {
		t.Fatal(refused)
	}
	inner, _ := out["inner"].(map[string]any)
	result, _ := inner["result"].(map[string]any)
	if caller, _ := result["caller"].(map[string]any); caller["id"] != "acme.auth" || result["depth"] != 2.0 {
		t.Fatalf("nested echo %+v", out)
	}
	// The caller cannot name itself, or anyone else, in the call.
	if _, refused := callAs(t, h, records["acme.jira"], `{"method":"acme.auth.echo","caller":{"id":"acme.auth"}}`); refused == nil || refused.Code != jsonrpc.CodeInvalidParams {
		t.Fatalf("a caller field was accepted: %v", refused)
	}
}

func TestHostRefusesACallTheCallerHoldsNoRightTo(t *testing.T) {
	h, records := callHost(t)
	rogue, jira := records["acme.rogue"], records["acme.jira"]
	unconsented := jira
	unconsented.Consent = &Consent{Capabilities: []ConsentItem{{Kind: ConsentProcess}}}
	outOfRange := jira
	outOfRange.Requires = &pluginapi.ManifestV2Requires{Plugins: map[string]string{"acme.auth": "^2.0"}}
	for name, c := range map[string]struct {
		from    Record
		request string
		code    int64
		want    string
	}{
		"not required":  {rogue, `{"method":"acme.auth.echo"}`, codeCapability, "requires.plugins does not name"},
		"not consented": {unconsented, `{"method":"acme.auth.echo"}`, codeCapability, "not consented"},
		"out of range":  {outOfRange, `{"method":"acme.auth.echo"}`, codeCapability, "needs plugin acme.auth ^2.0; version 1.2.0"},
		"undeclared":    {jira, `{"method":"acme.auth.missing"}`, jsonrpc.CodeMethodNotFound, "no enabled plugin declares"},
		"itself":        {jira, `{"method":"acme.jira.echo"}`, jsonrpc.CodeInvalidRequest, "own method"},
		"too big":       {jira, `{"method":"acme.auth.echo","params":{"text":"` + strings.Repeat("x", 17<<10) + `"}}`, codeCallLimit, "the limit is"},
		"big answer":    {jira, `{"method":"acme.auth.big"}`, codeCallLimit, "more than"},
		"callee error":  {jira, `{"method":"acme.auth.fail"}`, codeCallFailed, "refused the call"},
		"stolen parent": {jira, `{"method":"acme.auth.echo","parent":"call-999"}`, codeCallLimit, "parent"},
	} {
		if _, refused := callAs(t, h, c.from, c.request); refused == nil || refused.Code != c.code || !strings.Contains(refused.Message, c.want) {
			t.Errorf("%s: %v, want %d %q", name, refused, c.code, c.want)
		}
	}
}

// A call that misses the deadline fails, and the callee's process is
// stopped like a tool call that hung.
func TestHostBoundsACallByTheDeadline(t *testing.T) {
	h, records := callHost(t)
	h.limits.Deadline = 300 * time.Millisecond
	started := time.Now()
	if _, refused := callAs(t, h, records["acme.jira"], `{"method":"acme.auth.slow"}`); refused == nil || refused.Code != codeCallFailed || !strings.Contains(refused.Message, "in time") {
		t.Fatalf("slow call: %v", refused)
	}
	if elapsed := time.Since(started); elapsed > 3*time.Second {
		t.Fatalf("the call took %s", elapsed)
	}
}

// Two plugins that call each other stop at the depth limit when they pass
// the parent, and at the in-flight limit when they do not.
func TestCallsBetweenPluginsCannotRecurseWithoutLimit(t *testing.T) {
	h, records := callHost(t)
	targets := `"targets":["acme.jira.%s","acme.auth.%s"]`
	deepest := func(out map[string]any) (int, string) {
		hops := 0
		for {
			inner, _ := out["inner"].(map[string]any)
			if failure, _ := inner["error"].(map[string]any); failure != nil {
				message, _ := failure["message"].(string)
				return hops, message
			}
			result, _ := inner["result"].(map[string]any)
			if result == nil {
				return hops, ""
			}
			out, hops = result, hops+1
		}
	}
	for verb, c := range map[string]struct {
		hops int
		want string
	}{
		"bounce": {MaxCallDepth - 1, "calls deep"},
		"fresh":  {2*MaxCallsInFlight - 1, "calls in flight"},
	} {
		request := `{"method":"acme.auth.` + verb + `","params":{` + strings.ReplaceAll(targets, "%s", verb) + `}}`
		out, refused := callAs(t, h, records["acme.jira"], request)
		if refused != nil {
			t.Fatalf("%s: %v", verb, refused)
		}
		if hops, message := deepest(out); hops != c.hops || !strings.Contains(message, c.want) {
			t.Errorf("%s: stopped after %d hops with %q, want %d and %q", verb, hops, message, c.hops, c.want)
		}
	}
	h.callMu.Lock()
	defer h.callMu.Unlock()
	if len(h.calls) != 0 || len(h.outbound) != 0 {
		t.Fatalf("calls left open: %+v %+v", h.calls, h.outbound)
	}
}

// A point's owner reads the published entries of its own points only.
func TestExtensionsListShowsOnlyTheOwnersPoints(t *testing.T) {
	h, records := callHost(t)
	h.SetExtensions(func() pluginapi.ContributionSnapshot {
		return pluginapi.ContributionSnapshot{Revision: 7, Contributions: []pluginapi.Contribution{
			{Point: "acme.auth.providers", Owner: "acme.jira", OwnerVersion: "1.2.0", Value: json.RawMessage(`{"id":"jira"}`)},
			{Point: "acme.jira.providers", Owner: "acme.auth", OwnerVersion: "1.2.0", Value: json.RawMessage(`{"id":"auth"}`)},
		}}
	})
	out, refused := callAs(t, h, records["acme.jira"], `{"method":"acme.auth.extensions"}`)
	if refused != nil {
		t.Fatal(refused)
	}
	inner, _ := out["result"].(map[string]any)
	list, _ := inner["contributions"].([]any)
	if inner["revision"] != 7.0 || len(list) != 1 || list[0].(map[string]any)["point"] != "acme.auth.providers" {
		t.Fatalf("extensions %+v", out)
	}
}

func TestInstallChecksMethodsAndRequires(t *testing.T) {
	state := t.TempDir()
	env := func() []string { return append(os.Environ(), fixtureMode+"=calls") }
	t.Setenv(fixtureMode, "calls")
	for name, c := range map[string]struct {
		mutate func(map[string]any)
		want   string
	}{
		"foreign method": {func(m map[string]any) { m["methods"] = []any{map[string]any{"name": "acme.other.echo"}} }, "must start with the plugin id"},
		"no runtime": {func(m map[string]any) {
			delete(m, "runtime")
			delete(m, "extension_points")
		}, "need a runtime"},
		"self": {func(m map[string]any) { m["requires"] = map[string]any{"plugins": map[string]any{"acme.self": "*"}} }, "the plugin itself"},
		"bad range": {func(m map[string]any) {
			m["requires"] = map[string]any{"plugins": map[string]any{"acme.auth": "latest"}}
		}, "version range"},
	} {
		if _, err := Install(context.Background(), state, callPackage(t, "acme.self", nil, c.mutate), InstallOptions{environ: env}); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
	// requires.plugins is asked for at consent.
	record, err := Install(context.Background(), state, callPackage(t, "acme.self", map[string]string{"acme.auth": "^1.0"}, nil), InstallOptions{environ: env})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, item := range record.Consented() {
		found = found || item == ConsentItem{Kind: ConsentRequires, Value: "acme.auth"}
	}
	if !found {
		t.Fatalf("consent %+v", record.Consented())
	}
}
