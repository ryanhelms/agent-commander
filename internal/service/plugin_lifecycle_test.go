package service

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"agentcommander/internal/plugins"
	pluginapi "agentcommander/plugin-api"
)

// The plan's acceptance check for item 1.5: disabling a plugin removes its
// tools from coordinators and withdraws its contributions, the plugin's data
// stays, and enabling restores the tools for a new coordinator.
func TestDisableAndEnableApplyToTheNextCoordinator(t *testing.T) {
	dir := t.TempDir()
	record := installFakePlugin(t, dir)
	if err := plugins.Grant(dir, "acme.mqtt.list_topics", 1, dir, nil); err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(record.DataDir(dir), "state.json")
	if err := os.MkdirAll(filepath.Dir(data), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(data, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	host := plugins.NewHost(dir)
	t.Cleanup(host.Close)
	f := &fixture{t: t, dir: dir, p: recorder{make(chan LaunchSpec, 10), make(chan string, 10)}}
	var err error
	if f.api, err = NewWithTools(dir, f.p, ToolSource{Plugins: host}); err != nil {
		t.Fatal(err)
	}
	granted := []string{"acme.mqtt.list_topics"}
	contributed := func() int {
		t.Helper()
		return len(thirdParty(decodeSnapshot(t, f.call(http.MethodGet, "/v1/plugins/contributions", "", nil, http.StatusOK, ""))).Contributions)
	}

	// A record from before enable and disable existed is enabled.
	list := decodePlugins(t, f.call(http.MethodGet, "/v1/plugins", "", nil, http.StatusOK, ""))
	if p := list.Plugins[0]; p.State == plugins.StateDisabled || p.State == "" || !p.Loaded {
		t.Fatalf("an older record must stay enabled: %+v", p)
	}
	before := f.run()
	if ids := f.scopedTools(before); !slices.Equal(ids, granted) || contributed() != 2 {
		t.Fatalf("enabled: tools %v, %d contributions", ids, contributed())
	}

	list = decodePlugins(t, f.call(http.MethodPost, "/v1/plugins/acme.mqtt/disable", "", nil, http.StatusOK, ""))
	p := list.Plugins[0]
	if p.State != plugins.StateDisabled || !p.Loaded || list.RestartRequired || p.Tools[0].Grants[0].Active {
		t.Fatalf("after disable the Plugins page shows %+v restart=%v", p, list.RestartRequired)
	}
	if len(p.Tools[0].Grants) != 1 {
		t.Fatalf("disabling dropped the grant: %+v", p.Tools[0])
	}
	disabled := f.run()
	if ids := f.scopedTools(disabled); len(ids) != 0 {
		t.Fatalf("the coordinator started after disable lists %v", ids)
	}
	if ids := f.scopedTools(before); len(ids) != 0 {
		t.Fatalf("disabled tools remained visible to a running coordinator: %v", ids)
	}
	if n := contributed(); n != 0 {
		t.Fatalf("a disabled plugin still contributes %d entries", n)
	}
	if _, err := os.Stat(data); err != nil {
		t.Fatalf("disabling lost the plugin's data: %v", err)
	}
	// Disabling again changes nothing.
	f.call(http.MethodPost, "/v1/plugins/acme.mqtt/disable", "", nil, http.StatusOK, "")

	list = decodePlugins(t, f.call(http.MethodPost, "/v1/plugins/acme.mqtt/enable", "", nil, http.StatusOK, ""))
	if p := list.Plugins[0]; p.State == plugins.StateDisabled || !p.Loaded || !p.Tools[0].Grants[0].Active {
		t.Fatalf("after enable the Plugins page shows %+v", p)
	}
	enabled := f.run()
	if ids := f.scopedTools(enabled); !slices.Equal(ids, granted) || contributed() != 2 {
		t.Fatalf("enabled again: tools %v, %d contributions", ids, contributed())
	}
	if ids := f.scopedTools(before); len(ids) != 0 {
		t.Fatalf("old implementation regained access after re-enabling: %v", ids)
	}

	f.call(http.MethodPost, "/v1/plugins/acme.absent/enable", "", nil, http.StatusNotFound, "")
	f.call(http.MethodPost, "/v1/plugins/acme.absent/disable", "", nil, http.StatusNotFound, "")
}

// A service without live plugin binding records a disable and asks for a restart.
func TestDisableWithoutPluginHostNeedsRestart(t *testing.T) {
	dir := t.TempDir()
	installFakePlugin(t, dir)
	f := &fixture{t: t, dir: dir}
	var err error
	if f.api, err = New(dir, nil); err != nil {
		t.Fatal(err)
	}
	list := decodePlugins(t, f.call(http.MethodPost, "/v1/plugins/acme.mqtt/disable", "", nil, http.StatusOK, ""))
	if p := list.Plugins[0]; p.State != plugins.StateDisabled || !list.RestartRequired {
		t.Fatalf("after disable %+v restart=%v", p, list.RestartRequired)
	}
}

// An entry the contract schema refuses reports "contributions refused"; an
// entry that only waits for its point to be declared does not.
func TestPluginListReportsRefusedContributions(t *testing.T) {
	dir := t.TempDir()
	record := installFakePlugin(t, dir)
	record.API = plugins.SupportedAPI
	record.Contributes = &pluginapi.ManifestV2Contributes{
		Extensions: map[string][]json.RawMessage{"acme.other.kinds": {json.RawMessage(`{"id":"a"}`)}},
	}
	write := func() {
		t.Helper()
		raw, _ := json.Marshal(map[string]any{"schema": 2, "plugins": []plugins.Record{record}})
		replaceFile(t, filepath.Join(plugins.Root(dir), "installed.json"), string(raw))
	}
	write()
	routes := testPluginRoutes(t, dir)
	list, err := routes.snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if p := list.Plugins[0]; p.Problem != "" || p.State != plugins.StateEnabled {
		t.Fatalf("a waiting entry reported %q (%s)", p.Problem, p.State)
	}

	record.Contributes.Commands = []pluginapi.Command{{ID: "Not An Id", Title: "Open"}}
	write()
	routes = testPluginRoutes(t, dir)
	if list, err = routes.snapshot(); err != nil {
		t.Fatal(err)
	}
	p := list.Plugins[0]
	if !strings.Contains(p.Problem, "acme.mqtt 1.0.0 contributions refused: ") || !strings.Contains(p.Problem, "commands entry 0") ||
		strings.Contains(p.Problem, "acme.other.kinds") || p.State != plugins.StateDegraded {
		t.Fatalf("a refused entry reported %q (%s)", p.Problem, p.State)
	}
}
