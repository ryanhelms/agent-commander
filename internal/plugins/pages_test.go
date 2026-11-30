package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	pluginapi "agentcommander/plugin-api"
)

// pagePackage writes a schema 2 page plugin whose command is this test
// binary, serving pluginfixture. mutate may change the manifest.
func pagePackage(t *testing.T, id string, mutate func(map[string]any)) string {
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
	manifest := map[string]any{
		"schema": 2, "id": id, "version": "1.0.0", "api": "1", "name": "Pages",
		"runtime":      map[string]any{"command": []string{"bin/server"}, "env_allow": []string{fixtureMode}},
		"capabilities": map[string]any{"ui": []string{"page"}},
		"contributes": map[string]any{
			"pages": []any{map[string]any{"id": id + ".broker", "title": "Broker", "kind": "declarative",
				"sources": []string{id + ".messages", id + ".figures"}}},
			"nav.places": []any{map[string]any{"id": id + ".place", "title": "Broker", "mark": map[string]any{"symbol": "dot.radiowaves.left.and.right"}, "page": id + ".broker"}},
		},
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

func pageEnv() []string { return append(os.Environ(), fixtureMode+"=pages") }

// pageHost installs the fixture page plugin and reads it into a host whose
// clock and log the test controls.
type pageHost struct {
	*Host
	record Record
	page   string

	mu    sync.Mutex
	clock time.Time
	lines []string
}

func newPageHost(t *testing.T, id string) *pageHost {
	t.Helper()
	state := t.TempDir()
	t.Setenv(fixtureMode, "pages")
	if _, err := Install(context.Background(), state, pagePackage(t, id, nil), InstallOptions{environ: pageEnv}); err != nil {
		t.Fatal(err)
	}
	p := &pageHost{Host: NewHost(state), page: id + ".broker", clock: time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)}
	p.now = func() time.Time { p.mu.Lock(); defer p.mu.Unlock(); return p.clock }
	p.logf = func(format string, args ...any) {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.lines = append(p.lines, fmt.Sprintf(format, args...))
	}
	t.Cleanup(p.Close)
	set, err := p.Read()
	if err != nil || len(set.Records) != 1 || len(set.Problems) != 0 {
		t.Fatalf("read the page plugin: %v %+v", err, set)
	}
	p.record = set.Records[0]
	return p
}

func (p *pageHost) advance(d time.Duration) {
	p.mu.Lock()
	p.clock = p.clock.Add(d)
	p.mu.Unlock()
}

func (p *pageHost) logged() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.lines...)
}

func (p *pageHost) command(t *testing.T, command string, args string) map[string]any {
	t.Helper()
	raw, err := p.PageCommand(context.Background(), p.record, p.page, p.record.ID+"."+command, json.RawMessage(args))
	if err != nil {
		t.Fatalf("%s: %v", command, err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func (p *pageHost) source(t *testing.T, id string) pluginapi.PageSource {
	t.Helper()
	_, sources, err := p.PageState(p.record, p.page)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range sources {
		if s.Source == p.record.ID+"."+id {
			return s
		}
	}
	t.Fatalf("no source %s in %+v", id, sources)
	return pluginapi.PageSource{}
}

// The plan's acceptance check for item 3.1, first half: a fixture plugin
// renders a page and pushes updates the host keeps for the app.
func TestPluginRendersAPageAndPushesUpdates(t *testing.T) {
	p := newPageHost(t, "fixture.pages")
	view, err := p.RenderPage(context.Background(), p.record, p.page)
	if err != nil {
		t.Fatal(err)
	}
	kinds := []pluginapi.PageNodeKind{}
	for _, node := range view.Tree.Nodes {
		kinds = append(kinds, node.Kind)
	}
	if fmt.Sprint(kinds) != "[page_header fact_column live_list aside]" || view.Title != "Broker" || view.Revision != 1 {
		t.Fatalf("rendered %v, title %q, revision %d", kinds, view.Title, view.Revision)
	}
	if figures := p.source(t, "figures"); figures.Revision != 1 || figures.Value == nil || figures.Value.Facts[0].Value != "0" {
		t.Fatalf("the render's data did not seed the figures: %+v", figures)
	}

	wake, stop, err := p.WatchPage(p.record, p.page)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	waitFor(t, func() bool {
		open, _ := p.command(t, "status", "")["open"].([]any)
		return len(open) == 1 && open[0] == p.page
	}, "the plugin to learn the page is open")
	if api := p.command(t, "status", "")["host_api"]; api != SupportedAPI {
		t.Fatalf("the plugin saw host api %v", api)
	}

	if sent := p.command(t, "push", `{"count":3}`)["sent"]; sent != float64(3) {
		t.Fatalf("push sent %v", sent)
	}
	select {
	case <-wake:
	case <-time.After(5 * time.Second):
		t.Fatal("the watcher was not woken")
	}
	messages := p.source(t, "messages")
	if messages.Revision != 3 || messages.Dropped != 0 || messages.Value.Items[0].ID != "m3" {
		t.Fatalf("after three updates the source is %+v", messages)
	}
	if lines := p.logged(); len(lines) != 0 {
		t.Fatalf("accepted updates logged %v", lines)
	}

	// A press reaches the plugin only for a command the tree names.
	if selected := p.command(t, "select", `{"id":"m3"}`)["selected"]; selected != "m3" {
		t.Fatalf("select answered %v", selected)
	}
	if _, err := p.PageCommand(context.Background(), p.record, p.page, p.record.ID+".unnamed", nil); !errors.Is(err, ErrUnknownCommand) {
		t.Fatalf("an unnamed command reached the plugin: %v", err)
	}
	if _, err := p.RenderPage(context.Background(), p.record, p.record.ID+".absent"); !errors.Is(err, ErrNoPage) {
		t.Fatalf("an absent page: %v", err)
	}

	stop()
	waitFor(t, func() bool {
		open, _ := p.command(t, "status", "")["open"].([]any)
		return len(open) == 0
	}, "the plugin to learn the page closed")
}

// The plan's acceptance check for item 3.1, second half: an oversized or
// too-frequent update is dropped and logged, and so is one for a source no
// page declares.
func TestPageUpdatesOverBudgetAreDroppedAndLogged(t *testing.T) {
	p := newPageHost(t, "fixture.budget")
	if _, err := p.RenderPage(context.Background(), p.record, p.page); err != nil {
		t.Fatal(err)
	}

	// The clock stands still, so the burst of 20 is all a source gets.
	p.command(t, "push", `{"count":25}`)
	messages := p.source(t, "messages")
	if messages.Revision != DefaultLimits.Burst || messages.Dropped != 5 || messages.Value.Items[0].ID != "m20" {
		t.Fatalf("after 25 updates at once the source is revision %d, dropped %d", messages.Revision, messages.Dropped)
	}
	lines := p.logged()
	if len(lines) != 1 || !strings.Contains(lines[0], "dropped an update to fixture.budget.messages: more than 10 updates a second") {
		t.Fatalf("five drops in one second logged %q", lines)
	}

	// A second later the bucket holds ten again; the next report counts the
	// drops it held back.
	p.advance(time.Second)
	p.command(t, "push", `{"count":12}`)
	if messages = p.source(t, "messages"); messages.Revision != 30 || messages.Dropped != 7 {
		t.Fatalf("a second later the source is revision %d, dropped %d", messages.Revision, messages.Dropped)
	}
	if lines = p.logged(); len(lines) != 2 || !strings.Contains(lines[1], "(and 4 more since the last report)") {
		t.Fatalf("the second report: %q", lines)
	}

	p.advance(time.Minute)
	p.command(t, "push", fmt.Sprintf(`{"count":1,"bytes":%d}`, DefaultLimits.UpdateBytes))
	if messages = p.source(t, "messages"); messages.Revision != 30 || messages.Dropped != 8 {
		t.Fatalf("an oversized update changed the source: revision %d, dropped %d", messages.Revision, messages.Dropped)
	}
	if lines = p.logged(); len(lines) != 3 || !strings.Contains(lines[2], "exceeds the 65536 byte limit") {
		t.Fatalf("the oversized update logged %q", lines)
	}

	// Valid size, but not page data: a detail longer than the vocabulary allows.
	p.advance(time.Minute)
	p.command(t, "push", `{"count":1,"bytes":5000}`)
	if messages = p.source(t, "messages"); messages.Revision != 30 || messages.Dropped != 9 {
		t.Fatalf("invalid page data changed the source: revision %d, dropped %d", messages.Revision, messages.Dropped)
	}

	p.command(t, "push", `{"count":1,"source":"fixture.other.messages"}`)
	if lines = p.logged(); len(lines) != 5 || !strings.Contains(lines[4], `source "fixture.other.messages" is not declared`) {
		t.Fatalf("an undeclared source logged %q", lines)
	}
	if p.pages(p.record).pages.refusedCount() != 1 {
		t.Fatal("the undeclared source was not counted")
	}
}

// A watcher that arrives before anything started the process still opens
// the page: the process learns it when it starts.
func TestWatchBeforeRenderOpensThePage(t *testing.T) {
	p := newPageHost(t, "fixture.early")
	_, stop, err := p.WatchPage(p.record, p.page)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	waitFor(t, func() bool {
		open, _ := p.command(t, "status", "")["open"].([]any)
		return len(open) == 1 && open[0] == p.page
	}, "the plugin to learn the page is open")
}

// The plugin calls the host only with methods that exist, as notifications
// where the contract says so; anything else is refused and logged.
func TestPluginHostCallsAreRefusedOutsideTheContract(t *testing.T) {
	p := newPageHost(t, "fixture.calls")
	for _, call := range []struct {
		method string
		code   float64
	}{{"agentcommander/page/data", -32600}, {"agentcommander/host/secret", -32601}} {
		method, code := call.method, call.code
		p.command(t, "ask", fmt.Sprintf(`{"method":%q}`, method))
		waitFor(t, func() bool {
			asked, _ := p.command(t, "status", "")["asked"].(map[string]any)
			errorBody, _ := asked["error"].(map[string]any)
			return errorBody["code"] == code
		}, method+" to be refused")
	}
	if lines := p.logged(); len(lines) != 2 || !strings.Contains(lines[1], "unknown method agentcommander/host/secret") {
		t.Fatalf("refusals logged %q", lines)
	}

	// The capability check, for a plugin whose principal holds no page.
	hub := newPageHub(Principal{ID: "fixture.none", Version: "1", Sources: map[string]bool{"fixture.none.s": true}},
		DefaultLimits, time.Now, func(string, ...any) {})
	if _, err := hub.dispatch(MethodPageData, json.RawMessage(`{"source":"fixture.none.s","value":{}}`), false); err == nil || !strings.Contains(err.Error(), `capabilities.ui "page"`) {
		t.Fatalf("a plugin without the page capability: %v", err)
	}
	if _, sources := hub.snapshot(pluginapi.Page{Sources: []string{"fixture.none.s"}}); sources[0].Revision != 0 {
		t.Fatal("a refused call changed a source")
	}
}

// A changed page and a restarted process both make the next read render
// again; a restart forgets the data the old process sent.
func TestChangedPageAndRestartRenderAgain(t *testing.T) {
	p := newPageHost(t, "fixture.restart")
	if _, err := p.RenderPage(context.Background(), p.record, p.page); err != nil {
		t.Fatal(err)
	}
	p.command(t, "push", `{"count":2}`)
	p.command(t, "changed", "")
	revision, _, _ := p.PageState(p.record, p.page)
	if revision != 2 {
		t.Fatalf("page/changed left revision %d", revision)
	}
	if _, ok := p.pages(p.record).pages.tree(p.page); ok {
		t.Fatal("page/changed kept the old tree")
	}

	sup := p.pages(p.record)
	sup.mu.Lock()
	generation := sup.generation
	sup.mu.Unlock()
	sup.discard(generation)
	view, err := p.RenderPage(context.Background(), p.record, p.page)
	if err != nil {
		t.Fatal(err)
	}
	if view.Revision != 3 {
		t.Fatalf("after a restart the page is revision %d", view.Revision)
	}
	if messages := p.source(t, "messages"); messages.Value != nil {
		t.Fatalf("a restart kept the old process's data: %+v", messages)
	}
}

// A page whose tree is a file in the package draws with no process, and
// install refuses page contributions the host could not serve.
func TestStaticPagesAndPageInstallChecks(t *testing.T) {
	state := t.TempDir()
	static := func(tree string) func(map[string]any) {
		return func(m map[string]any) {
			delete(m, "runtime")
			m["contributes"].(map[string]any)["pages"] = []any{map[string]any{"id": "fixture.static.broker", "title": "Broker", "kind": "declarative", "source": "pages/broker.json"}}
			m["static_tree"] = tree
		}
	}
	write := func(mutate func(map[string]any)) string {
		dir := pagePackage(t, "fixture.static", mutate)
		raw, _ := os.ReadFile(filepath.Join(dir, ManifestName))
		var m map[string]any
		_ = json.Unmarshal(raw, &m)
		if tree, ok := m["static_tree"].(string); ok {
			delete(m, "static_tree")
			raw, _ = json.Marshal(m)
			_ = os.WriteFile(filepath.Join(dir, ManifestName), raw, 0o644)
			_ = os.MkdirAll(filepath.Join(dir, "pages"), 0o755)
			_ = os.WriteFile(filepath.Join(dir, "pages", "broker.json"), []byte(tree), 0o644)
		}
		return dir
	}

	if _, err := Install(context.Background(), state, write(static(`{"nodes":[{"kind":"button"}]}`)), InstallOptions{}); err == nil || !strings.Contains(err.Error(), "page vocabulary") {
		t.Fatalf("a static tree outside the vocabulary: %v", err)
	}
	noUI := func(m map[string]any) { delete(m, "capabilities") }
	if _, err := Install(context.Background(), state, write(noUI), InstallOptions{environ: pageEnv}); err == nil || !strings.Contains(err.Error(), `declare capabilities.ui "page"`) {
		t.Fatalf("a page without the page capability: %v", err)
	}
	noRuntime := func(m map[string]any) { delete(m, "runtime") }
	if _, err := Install(context.Background(), state, write(noRuntime), InstallOptions{}); err == nil || !strings.Contains(err.Error(), "needs a runtime") {
		t.Fatalf("a rendered page without a runtime: %v", err)
	}

	record, err := Install(context.Background(), state, write(static(`{"title":"Help","nodes":[{"kind":"callout","title":"Static"}]}`)), InstallOptions{})
	if err != nil {
		t.Fatal(err)
	}
	host := NewHost(state)
	t.Cleanup(host.Close)
	if _, err := host.Read(); err != nil {
		t.Fatal(err)
	}
	view, err := host.RenderPage(context.Background(), record, "fixture.static.broker")
	if err != nil || view.Tree.Nodes[0].Title != "Static" || host.Running() != 0 {
		t.Fatalf("static page %+v, %v, %d processes", view, err, host.Running())
	}
}

func waitFor(t *testing.T, ok func() bool, what string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
