package actions

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// pageCommander is the owner's Commander service as the device-class page
// routes answer: it checks the device header and counts each route.
func pageCommander(t *testing.T, presses *atomic.Int32) string {
	t.Helper()
	mux := http.NewServeMux()
	peer := func(w http.ResponseWriter, r *http.Request) bool {
		if r.Header.Get(devicePeerHeader) != "peer-ines" || r.Header.Get("Authorization") != "" {
			t.Errorf("%s %s: device header %q", r.Method, r.URL.Path, r.Header.Get(devicePeerHeader))
			w.WriteHeader(http.StatusForbidden)
			return false
		}
		return true
	}
	mux.HandleFunc("GET /v1/device/plugins/pages", func(w http.ResponseWriter, r *http.Request) {
		if peer(w, r) {
			fmt.Fprint(w, `{"pages":[{"plugin":"acme.mqtt","plugin_name":"MQTT","plugin_version":"1.0.0","page":"acme.mqtt.broker","title":"Broker"}]}`)
		}
	})
	mux.HandleFunc("GET /v1/device/plugins/{id}/pages/{page}", func(w http.ResponseWriter, r *http.Request) {
		if !peer(w, r) {
			return
		}
		if r.PathValue("page") != "acme.mqtt.broker" {
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"error":"/Users/owner/.agent-commander/plugins/acme.mqtt missing"}`)
			return
		}
		fmt.Fprint(w, `{"plugin":"acme.mqtt","version":"1.0.0","page":"acme.mqtt.broker","title":"Broker","revision":2,"tree":{"nodes":[]},"sources":[]}`)
	})
	mux.HandleFunc("POST /v1/device/plugins/{id}/pages/{page}/commands", func(w http.ResponseWriter, r *http.Request) {
		if !peer(w, r) {
			return
		}
		body, _ := io.ReadAll(r.Body)
		var press struct {
			Command string          `json:"command"`
			Args    json.RawMessage `json:"args"`
		}
		if json.Unmarshal(body, &press) != nil || press.Command != "acme.mqtt.clear" || string(press.Args) != `{"topic":"a"}` {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		presses.Add(1)
		fmt.Fprint(w, `{"result":{"cleared":1}}`)
	})
	return serveCommander(t, mux)
}

// The plan's acceptance check for item 7.5 at the owner's device: a remote
// plugin page is refused without a Watch grant and served with one; a press
// also needs a current Control hand-over; a revoked grant refuses the next
// request; no local path reaches the peer.
func TestPluginPagesNeedTheWatchGrantAndPressesNeedControl(t *testing.T) {
	var presses atomic.Int32
	watch := Grant{Peer: "peer-ines", Resource: "res-1", Action: "agent.watch", ExpiresAt: time.Now().Add(time.Hour), Approval: "auto"}
	controlled := false
	cfg := Config{
		StateDir: t.TempDir(), CommanderSocket: pageCommander(t, &presses),
		Resources:  []Resource{{ID: "res-1", Name: "worker", Kind: "agent", Target: "worker-1"}},
		Controlled: func(peer, resource string) bool { return controlled && peer == "peer-ines" && resource == "res-1" },
	}
	n := 0
	run := func(payload string) (map[string]any, error) {
		n++
		raw, err := Execute(t.Context(), cfg, Request{ID: fmt.Sprintf("rq-%d", n), Peer: "peer-ines", Resource: "res-1", Action: "agent.watch", Payload: json.RawMessage(payload)})
		if err != nil {
			return nil, err
		}
		var out map[string]any
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("answer %s: %v", raw, err)
		}
		return out, nil
	}
	const read = `{"page":{"plugin":"acme.mqtt","page":"acme.mqtt.broker"}}`
	const press = `{"page":{"plugin":"acme.mqtt","page":"acme.mqtt.broker","command":"acme.mqtt.clear","args":{"topic":"a"}}}`

	// No grant: refused before the service is asked.
	if _, err := run(read); !errors.Is(err, ErrDenied) {
		t.Fatalf("without a grant: %v", err)
	}
	cfg.Grants = []Grant{watch}
	if out, err := run(`{"pages":{}}`); err != nil || len(out["pages"].([]any)) != 1 {
		t.Fatalf("list: %v %v", out, err)
	}
	if out, err := run(read); err != nil || out["page"] != "acme.mqtt.broker" || out["revision"] != 2.0 {
		t.Fatalf("read: %v %v", out, err)
	}
	// A press needs Control as well.
	if _, err := run(press); !errors.Is(err, ErrDenied) || presses.Load() != 0 {
		t.Fatalf("press without Control: %v (%d presses)", err, presses.Load())
	}
	controlled = true
	if out, err := run(press); err != nil || presses.Load() != 1 || out["result"].(map[string]any)["cleared"] != 1.0 {
		t.Fatalf("press with Control: %v %v", out, err)
	}
	// The service's failure text, with its local path, never reaches the peer.
	_, err := run(`{"page":{"plugin":"acme.mqtt","page":"acme.mqtt.absent"}}`)
	if !errors.Is(err, ErrInvalid) || FailureReason(err) != "the page is not available" || strings.Contains(FailureReason(err), "/Users") {
		t.Fatalf("missing page: %v %q", err, FailureReason(err))
	}
	// Revoking the Watch grant refuses the next read and press.
	cfg.Grants = nil
	if _, err := run(read); !errors.Is(err, ErrDenied) {
		t.Fatalf("after revocation: %v", err)
	}
	if _, err := run(press); !errors.Is(err, ErrDenied) || presses.Load() != 1 {
		t.Fatalf("press after revocation: %v", err)
	}
	// An expired grant is the same as none.
	expired := watch
	expired.ExpiresAt = time.Now().Add(-time.Minute)
	cfg.Grants = []Grant{expired}
	if _, err := run(read); !errors.Is(err, ErrDenied) {
		t.Fatalf("expired grant: %v", err)
	}
}

// A malformed page request is refused before the service is asked, and the
// older owner's payload shape refuses the new fields: an owner device that
// predates pages answers invalid_request, never a transcript.
func TestPluginPageRequestsAreStrict(t *testing.T) {
	cfg := Config{CommanderSocket: serveCommander(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("the service was asked: %s %s", r.Method, r.URL)
	}))}
	for _, payload := range []string{
		`{"pages":{},"page":{"plugin":"acme.mqtt","page":"p"}}`,
		`{"after":"c1","pages":{}}`,
		`{"page":{"plugin":"acme","page":"p"}}`,
		`{"page":{"plugin":"acme.mqtt","page":"../x"}}`,
		`{"page":{"plugin":"acme.mqtt","page":"p","args":{}}}`,
		`{"page":{"plugin":"acme.mqtt","page":"p","command":"c","args":[1]}}`,
		`{"page":{"plugin":"acme.mqtt","page":"p","extra":1}}`,
		`{"pages":{"all":true}}`,
	} {
		if _, err := watchHandler(t.Context(), cfg, Resource{Target: "worker"}, Request{Peer: "peer-ines", Payload: json.RawMessage(payload)}, "", false); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", payload, err)
		}
	}
	var older struct {
		After string `json:"after"`
	}
	if strict([]byte(`{"page":{"plugin":"acme.mqtt","page":"p"}}`), &older) == nil {
		t.Fatal("the older payload shape accepts a page request")
	}
	if contract, ok := ContractFor("agent.watch"); !ok || !json.Valid(contract.PayloadSchema) || !strings.Contains(string(contract.PayloadSchema), `"page"`) {
		t.Fatalf("agent.watch contract: %s", contract.PayloadSchema)
	}
}

// Execute runs a recoverable action again for a receipt left "started" by a
// crash. A read may repeat; a press may already have reached the plugin, so
// its recovery is uncertain and the service is not asked again.
func TestPluginPagePressIsNotRepeatedOnRecovery(t *testing.T) {
	var presses atomic.Int32
	cfg := Config{CommanderSocket: pageCommander(t, &presses), Controlled: func(string, string) bool { return true }}
	handle := func(payload string) error {
		_, err := watchHandler(t.Context(), cfg, Resource{Target: "worker"}, Request{Peer: "peer-ines", Resource: "res-1", Payload: json.RawMessage(payload)}, "", true)
		return err
	}
	if err := handle(`{"page":{"plugin":"acme.mqtt","page":"acme.mqtt.broker","command":"acme.mqtt.clear","args":{"topic":"a"}}}`); !errors.Is(err, ErrUncertain) || presses.Load() != 0 {
		t.Fatalf("recovered press: %v (%d presses)", err, presses.Load())
	}
	if err := handle(`{"page":{"plugin":"acme.mqtt","page":"acme.mqtt.broker"}}`); err != nil {
		t.Fatalf("recovered read: %v", err)
	}
}
