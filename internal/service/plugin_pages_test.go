package service

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"agentcommander/internal/plugins"
	pluginapi "agentcommander/plugin-api"
)

// installPagePlugin installs pluginfixture, with this test binary as its
// program, and returns a service bound to it through a plugin host.
func installPagePlugin(t *testing.T) *fixture {
	t.Helper()
	dir := t.TempDir()
	pkg := t.TempDir()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	program, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(pkg, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkg, "bin", "server"), program, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := map[string]any{
		"schema": 2, "id": "fixture.pages", "version": "1.0.0", "api": "1", "name": "Pages",
		"runtime":      map[string]any{"command": []string{"bin/server"}, "env_allow": []string{pageFixtureMode}},
		"capabilities": map[string]any{"ui": []string{"page"}},
		"contributes": map[string]any{"pages": []any{map[string]any{
			"id": "fixture.pages.broker", "title": "Broker", "kind": "declarative",
			"sources": []string{"fixture.pages.messages", "fixture.pages.figures"},
		}}},
	}
	raw, _ := json.Marshal(manifest)
	if err := os.WriteFile(filepath.Join(pkg, plugins.ManifestName), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv(pageFixtureMode, "pages")
	if _, err := plugins.Install(context.Background(), dir, pkg, plugins.InstallOptions{}); err != nil {
		t.Fatal(err)
	}
	host := plugins.NewHost(dir)
	t.Cleanup(host.Close)
	f := &fixture{t: t, dir: dir, p: recorder{make(chan LaunchSpec, 10), make(chan string, 10)}}
	if f.api, err = NewWithTools(dir, f.p, ToolSource{Plugins: host}); err != nil {
		t.Fatal(err)
	}
	return f
}

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

type pageFrame struct {
	event string
	data  []byte
}

func readFrames(t *testing.T, body io.Reader) <-chan pageFrame {
	frames := make(chan pageFrame, 64)
	go func() {
		defer close(frames)
		scanner := bufio.NewScanner(body)
		scanner.Buffer(make([]byte, 1<<20), 1<<20)
		var event string
		for scanner.Scan() {
			line := scanner.Text()
			switch {
			case strings.HasPrefix(line, "event: "):
				event = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				frames <- pageFrame{event, []byte(strings.TrimPrefix(line, "data: "))}
			}
		}
	}()
	return frames
}

// nextSource reads frames until a data frame for source satisfies ok.
func nextSource(t *testing.T, frames <-chan pageFrame, source string, ok func(pluginapi.PageSource) bool) pluginapi.PageSource {
	t.Helper()
	timeout := time.After(5 * time.Second)
	for {
		select {
		case frame, open := <-frames:
			if !open {
				t.Fatal("the page stream ended")
			}
			if frame.event != "data" {
				continue
			}
			var s pluginapi.PageSource
			if err := json.Unmarshal(frame.data, &s); err != nil {
				t.Fatal(err)
			}
			if s.Source == source && ok(s) {
				return s
			}
		case <-timeout:
			t.Fatalf("no data frame for %s arrived", source)
		}
	}
}

// The plan's acceptance check for item 3.1 through the owner routes: the app
// reads the fixture plugin's page, follows its updates and sends a press; an
// oversized or too-frequent update is dropped and logged.
func TestPluginPageRoutesRenderStreamAndBudget(t *testing.T) {
	logs := &lockedBuffer{}
	log.SetOutput(logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	f := installPagePlugin(t)
	const page = "/v1/plugins/fixture.pages/pages/fixture.pages.broker"

	var view pluginapi.PageView
	if err := json.Unmarshal(f.call(http.MethodGet, page, "", nil, http.StatusOK, ""), &view); err != nil {
		t.Fatal(err)
	}
	if len(view.Tree.Nodes) != 4 || view.Revision != 1 || len(view.Sources) != 2 || view.Sources[1].Value == nil {
		t.Fatalf("the page reads %+v", view)
	}

	server := httptest.NewServer(f.api)
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	request, _ := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+page+"/events", nil)
	response, err := http.DefaultClient.Do(request)
	if err != nil || response.StatusCode != http.StatusOK {
		t.Fatalf("open the page stream: %v %v", err, response)
	}
	defer response.Body.Close()
	frames := readFrames(t, response.Body)
	if first := <-frames; first.event != "page" || string(first.data) != `{"revision":1}` {
		t.Fatalf("the stream opened with %s %s", first.event, first.data)
	}
	nextSource(t, frames, "fixture.pages.figures", func(s pluginapi.PageSource) bool { return s.Revision == 1 })

	press := func(command, args string, code int) []byte {
		return f.call(http.MethodPost, page+"/commands", "", json.RawMessage(`{"command":"fixture.pages.`+command+`","args":`+args+`}`), code, "")
	}
	if body := press("push", `{"count":3}`, http.StatusOK); !strings.Contains(string(body), `"sent":3`) {
		t.Fatalf("push answered %s", body)
	}
	messages := nextSource(t, frames, "fixture.pages.messages", func(s pluginapi.PageSource) bool { return s.Revision == 3 })
	if messages.Value == nil || messages.Value.Items[0].ID != "m3" || messages.Dropped != 0 {
		t.Fatalf("after three updates the stream sent %+v", messages)
	}

	press("push", `{"count":40}`, http.StatusOK)
	flooded := nextSource(t, frames, "fixture.pages.messages", func(s pluginapi.PageSource) bool { return s.Dropped > 0 && s.Revision+s.Dropped == 43 })
	if flooded.Revision > 3+plugins.DefaultLimits.Burst+2 {
		t.Fatalf("40 updates at once were all but %d accepted", flooded.Dropped)
	}
	// The drop log reports once a second per source; wait out the flood's report.
	time.Sleep(1100 * time.Millisecond)
	press("push", `{"count":1,"bytes":70000}`, http.StatusOK)
	nextSource(t, frames, "fixture.pages.messages", func(s pluginapi.PageSource) bool { return s.Dropped == flooded.Dropped+1 })
	for _, want := range []string{"dropped an update to fixture.pages.messages: more than 10 updates a second", "exceeds the 65536 byte limit"} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("the service log lacks %q:\n%s", want, logs)
		}
	}

	press("unnamed", `{}`, http.StatusBadRequest)
	f.call(http.MethodGet, "/v1/plugins/fixture.pages/pages/fixture.pages.absent", "", nil, http.StatusNotFound, "")
	f.call(http.MethodGet, page, "worker-token", nil, http.StatusForbidden, "")
	f.call(http.MethodPost, "/v1/plugins/fixture.pages/disable", "", nil, http.StatusOK, "")
	f.call(http.MethodGet, page, "", nil, http.StatusNotFound, "")
}
