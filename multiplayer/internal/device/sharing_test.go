package device

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"agentcommander.network/pilot/internal/actions"
	"agentcommander.network/pilot/internal/control"
	"agentcommander.network/pilot/internal/identity"
)

func TestTrayResourceAndGrantRoundTrip(t *testing.T) {
	// Exercise the device's real worker-info request. Keep the socket path short on macOS.
	socket := filepath.Join("/tmp", "ac-share-"+newID()[:10]+".sock")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	commander := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/ag-ui/workers/worker" || r.Method != "GET" {
			http.NotFound(w, r)
			return
		}
		json.NewEncoder(w).Encode(map[string]string{"workerId": "worker", "role": "worker", "client": "Claude Code", "model": "worker-model"})
	})}
	go commander.Serve(ln)
	t.Cleanup(func() { commander.Close() })

	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/profile", func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(control.User{User: "alice", Handle: "alice"})
	})
	mux.HandleFunc("GET /v1/friends", func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"friends": []Friend{}})
	})
	mux.HandleFunc("GET /v1/users/bob", func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(control.User{User: "bob", Handle: "bob"})
	})
	var own control.Resource
	mux.HandleFunc("PUT /v1/resources/agent", func(w http.ResponseWriter, r *http.Request) {
		own = control.Resource{ID: "agent", Device: "mac", Owner: "alice", Handle: "alice"}
		if err := json.NewDecoder(r.Body).Decode(&own); err != nil {
			t.Error(err)
		}
	})
	mux.HandleFunc("GET /v1/resources", func(w http.ResponseWriter, _ *http.Request) {
		shared := control.Resource{ID: "other-agent", Device: "other-mac", Owner: "bob", Handle: "bob", Kind: "agent", Capabilities: &control.Capabilities{Harness: "codex"}, Endorsements: []control.Endorsement{{Handle: "sam", Skill: "reviews"}}}
		json.NewEncoder(w).Encode(map[string]any{"resources": []control.Resource{own, shared}, "directory": []control.DirectoryResource{{Resource: shared}}})
	})
	var grants []control.Grant
	mux.HandleFunc("GET /v1/grants", func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"grants": grants})
	})
	mux.HandleFunc("PUT /v1/grants/agent/bob", func(w http.ResponseWriter, r *http.Request) {
		g := control.Grant{Resource: "agent", Grantee: "bob", Handle: "bob", Owner: "alice", Device: "mac"}
		if err := json.NewDecoder(r.Body).Decode(&g); err != nil {
			t.Error(err)
		}
		for _, limit := range g.Limits {
			g.Actions = append(g.Actions, limit.Action)
			if g.ExpiresAt.Before(limit.ExpiresAt) {
				g.ExpiresAt = limit.ExpiresAt
			}
			g.MaxUses += limit.MaxUses
		}
		grants = []control.Grant{g}
	})
	relay := httptest.NewServer(mux)
	t.Cleanup(relay.Close)
	s := identity.Session{User: "alice", Device: "mac", ExpiresAt: time.Now().Add(time.Hour)}
	a := &Agent{cfg: Config{Dir: t.TempDir(), Relay: relay.URL, CommanderSocket: socket}, http: relay.Client(), creds: credentials{Session: s}}
	h := a.Handler()
	trayCall := func(verb string, in any) json.RawMessage {
		t.Helper()
		data, why := call(t, h, verb, in)
		if why != "" {
			t.Fatalf("%s: %s", verb, why)
		}
		return data
	}
	slots := 2
	caps := &control.Capabilities{Slots: &slots, Tools: []string{"git"}, Environments: []string{"gpu"}}
	trayCall("resource-add", input{ID: "agent", Name: "Agent", Kind: "agent", Target: "worker", Capabilities: caps})
	want := *caps
	want.Harness, want.Model = "claude", "worker-model"
	if !reflect.DeepEqual(own.Capabilities, &want) {
		t.Fatalf("published capabilities: %+v, want %+v", own.Capabilities, want)
	}
	trayCall("resource-update", input{ID: "agent", Capabilities: &control.Capabilities{Harness: "other", Model: "owner-model", Tools: []string{}}})
	want.Harness, want.Model, want.Tools = "other", "owner-model", []string{}
	if !reflect.DeepEqual(own.Capabilities, &want) {
		t.Fatalf("updated capabilities: %+v, want %+v", own.Capabilities, want)
	}
	trayCall("resource-add", input{ID: "agent", Name: "Agent", Kind: "agent", Target: "worker"})
	if !reflect.DeepEqual(own.Capabilities, &want) {
		t.Fatalf("re-enrolling overwrote owner settings: %+v", own.Capabilities)
	}

	trayCall("grant", input{Resource: "agent", Handle: "bob", Capability: "agent.ask", MaxUses: 3, Approval: "auto", BudgetTokens: 70, Attribution: "requester"})
	trayCall("grant", input{Resource: "agent", Handle: "bob", Capability: "agent.handoff", MaxUses: 1})
	if len(grants) != 1 || len(grants[0].Limits) != 2 {
		t.Fatalf("published grants: %+v", grants)
	}
	limits := grants[0].Limits
	if limits[0].Approval != "auto" || limits[0].BudgetTokens != 70 || limits[0].Attribution != "requester" ||
		limits[1].Approval != "ask" || limits[1].BudgetTokens != 0 || limits[1].Attribution != "owner" {
		t.Fatalf("published grant limits: %+v", limits)
	}
	if err := a.loadPolicy(s.User); err != nil {
		t.Fatal(err)
	}
	if len(a.policy.Grants) != 2 || a.policy.Grants[0].Approval != "auto" || a.policy.Grants[0].BudgetTokens != 70 ||
		a.policy.Grants[0].Attribution != "requester" || a.policy.Grants[1].Approval != "ask" || a.policy.Grants[1].Attribution != "owner" {
		t.Fatalf("persisted grant policy: %+v", a.policy.Grants)
	}
	// A stricter published budget and a relay-only action are display data.
	grants[0].Limits[0].BudgetTokens = 65
	grants[0].Actions = append(grants[0].Actions, "agent.suggest")
	grants[0].Limits = append(grants[0].Limits, control.LimitUsage{Limit: control.Limit{
		Action: "agent.suggest", MaxUses: 1, ExpiresAt: s.ExpiresAt, Approval: "auto", Attribution: "owner",
	}})
	var status struct {
		Resources, Shared, Directory []control.Resource
		Grants                       []trayGrant
	}
	if err := json.Unmarshal(trayCall("status", input{}), &status); err != nil {
		t.Fatal(err)
	}
	if len(status.Resources) != 1 || !reflect.DeepEqual(status.Resources[0].Capabilities, &want) ||
		len(status.Shared) != 1 || len(status.Directory) != 1 || status.Shared[0].Capabilities == nil || status.Shared[0].Capabilities.Harness != "codex" ||
		!reflect.DeepEqual(status.Shared[0].Capabilities, status.Directory[0].Capabilities) ||
		!slices.Equal(status.Directory[0].Endorsements, []control.Endorsement{{Handle: "sam", Skill: "reviews"}}) ||
		!slices.Equal(status.Shared[0].Endorsements, status.Directory[0].Endorsements) {
		t.Fatalf("status resources: %+v", status)
	}
	if len(status.Grants) != 3 || status.Grants[0].Approval != "auto" || status.Grants[0].BudgetTokens != 65 || status.Grants[0].Attribution != "requester" ||
		status.Grants[1].Approval != "ask" || status.Grants[1].Attribution != "owner" || status.Grants[1].MaxUses != 1 || status.Grants[2].Approval != "auto" {
		t.Fatalf("status grant limits: %+v", status.Grants)
	}
	if err := a.loadPolicy(s.User); err != nil {
		t.Fatal(err)
	}
	if len(a.policy.Published) != 3 || a.policy.Published[0].BudgetTokens != 65 || a.policy.Published[2].Capability != "agent.suggest" {
		t.Fatalf("relay display limits were not persisted: %+v", a.policy.Published)
	}
	enforced := a.localConfig(s).Grants
	if len(enforced) != 2 || enforced[0].BudgetTokens != 70 || enforced[1].Action != "agent.handoff" {
		t.Fatalf("relay display limits changed local authorization: %+v", enforced)
	}
	before, err := os.Stat(a.policyPath(s.User))
	if err != nil {
		t.Fatal(err)
	}
	trayCall("status", input{})
	after, err := os.Stat(a.policyPath(s.User))
	if err != nil || !os.SameFile(before, after) {
		t.Fatalf("unchanged status replaced the persisted policy: %v", err)
	}
	legacy := &grants[0].Limits[0]
	legacy.Approval, legacy.Attribution, legacy.BudgetTokens = "", "", 0
	if err := json.Unmarshal(trayCall("status", input{}), &status); err != nil {
		t.Fatal(err)
	}
	if got := status.Grants[0]; got.Approval != "auto" || got.Attribution != "requester" || got.BudgetTokens != 70 {
		t.Fatalf("older relay hid the owner's local settings: %+v", got)
	}

	// Simulate a local grant predating the explicit usage ID. Editing its
	// expiry must retain its receipt ledger, even across a device restart.
	a.policy.Grants[0].UsageID = ""
	ledger := a.policy.Grants[0].ReceiptKey()
	edit := input{Handle: "bob", Resource: "agent", Capability: "agent.ask", Approval: "auto",
		MaxUses: 10, BudgetTokens: 100, ExpiresAt: time.Now().Add(48 * time.Hour)}
	trayCall("grant", edit)
	if err := a.loadPolicy(s.User); err != nil {
		t.Fatal(err)
	}
	ask := a.policy.Grants[1]
	if ask.Action != "agent.ask" || ask.ReceiptKey() != ledger {
		t.Fatalf("editing the grant reset its receipt ledger: %+v", ask)
	}
	trayCall("revoke", input{ID: ask.ID})
	trayCall("grant", edit)
	if ask := a.policy.Grants[1]; ask.Action != "agent.ask" || ask.ReceiptKey() == ledger {
		t.Fatalf("a new grant inherited the revoked grant's ledger: %+v", ask)
	}
}

func TestTrayHostPublishesEnrolledCapabilities(t *testing.T) {
	type publication struct {
		Capabilities *struct {
			Tools, Environments []string
			Commands            []map[string]any
		}
	}
	var got publication
	mux := http.NewServeMux()
	mux.HandleFunc("PUT /v1/resources/mac", func(w http.ResponseWriter, r *http.Request) {
		got = publication{}
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Error(err)
		}
	})
	dir := t.TempDir()
	file := filepath.Join(dir, "commands.json")
	write := func(commands ...actions.HostCommand) {
		t.Helper()
		if err := save(file, map[string]any{"commands": commands}); err != nil {
			t.Fatal(err)
		}
	}
	first := actions.HostCommand{Name: "lint", Args: []string{"check"}, Dir: dir, Environment: "ios"}
	second := actions.HostCommand{Name: "test", Args: []string{"test"}, Dir: dir, Environment: "ios", AllowArgs: true}
	write(first, second)
	s := identity.Session{User: "alice", Device: "mac", ExpiresAt: time.Now().Add(time.Hour)}
	a := &Agent{cfg: Config{Dir: dir, Relay: testRelayURL}, http: &http.Client{Transport: relayTransport{mux}}, creds: credentials{Session: s}}
	h := a.Handler()
	_, why := call(t, h, "resource-add", input{ID: "mac", Name: "Mac", Kind: "host", Target: file})
	if why != "" || got.Capabilities == nil || !slices.Equal(got.Capabilities.Tools, []string{"lint", "test"}) || !slices.Equal(got.Capabilities.Environments, []string{"ios"}) {
		t.Fatalf("host enrollment: %+v, %s", got.Capabilities, why)
	}
	wantCommands := []map[string]any{
		{"name": "lint", "allowArgs": false, "environment": "ios"},
		{"name": "test", "allowArgs": true, "environment": "ios"},
	}
	if !reflect.DeepEqual(got.Capabilities.Commands, wantCommands) {
		t.Fatalf("published commands: %+v, want %+v", got.Capabilities.Commands, wantCommands)
	}
	second.Environment = ""
	second.AllowArgs = false
	write(second)
	_, why = call(t, h, "resource-update", input{Resource: "mac", Name: "Build Mac"})
	if why != "" || got.Capabilities == nil || !slices.Equal(got.Capabilities.Tools, []string{"test"}) || len(got.Capabilities.Environments) != 0 {
		t.Fatalf("host update retained withdrawn capabilities: %+v, %s", got.Capabilities, why)
	}
	if !reflect.DeepEqual(got.Capabilities.Commands, []map[string]any{{"name": "test", "allowArgs": false}}) {
		t.Fatalf("updated commands: %+v", got.Capabilities.Commands)
	}
}

func TestTrayGroupGrantsFollowMembership(t *testing.T) {
	s := identity.Session{User: "owner", Device: "mac", ExpiresAt: time.Now().Add(time.Hour)}
	mux := http.NewServeMux()
	peers := []string{"bob"}
	var limits []control.Limit
	mux.HandleFunc("PUT /v1/grants/worker/group:team", func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Limits []control.Limit }
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		limits = body.Limits
	})
	mux.HandleFunc("GET /v1/grants", func(w http.ResponseWriter, r *http.Request) {
		rows := []control.Grant{}
		for _, peer := range peers {
			g := control.Grant{Resource: "worker", Device: s.Device, Owner: s.User, Grantee: peer, Handle: peer}
			for _, l := range limits {
				g.Actions = append(g.Actions, l.Action)
				g.Limits = append(g.Limits, control.LimitUsage{Limit: l})
			}
			g.Sources = map[string][]string{"team": g.Actions}
			rows = append(rows, g)
		}
		json.NewEncoder(w).Encode(map[string]any{"grants": rows})
	})
	a := &Agent{cfg: Config{Dir: t.TempDir(), Relay: testRelayURL}, http: &http.Client{Transport: relayTransport{mux}},
		creds: credentials{Session: s}, policy: localPolicy{Resources: []actions.Resource{{ID: "worker", Kind: "agent"}}}}
	h := a.Handler()
	grant := func(action string, ask string) {
		t.Helper()
		_, why := call(t, h, "grant", input{Resource: "worker", Group: "team", Capability: action, Approval: ask, MaxUses: 3, BudgetTokens: 20, Attribution: "requester"})
		if why != "" {
			t.Fatal(why)
		}
	}
	grant("agent.ask", "ask")
	bob := a.policy.Grants
	if len(bob) != 1 || bob[0].Peer != "bob" || bob[0].Group != "team" || bob[0].Approval != "ask" || bob[0].BudgetTokens != 20 || bob[0].MaxUses != 3 || bob[0].Attribution != "requester" {
		t.Fatalf("initial expansion: %+v", bob)
	}
	askLedger := bob[0].ReceiptKey()
	grant("agent.handoff", "auto")
	if len(limits) != 2 || len(a.policy.Grants) != 2 || a.policy.Grants[0].ReceiptKey() != askLedger {
		t.Fatalf("second action replaced the first grant: %+v", a.policy.Grants)
	}
	if err := a.loadPolicy(s.User); err != nil {
		t.Fatal(err)
	}
	peers = []string{"cara"}
	if _, err := a.readGrants(t.Context(), s); err != nil {
		t.Fatal(err)
	}
	enforced := a.localConfig(s).Grants
	if len(enforced) != 2 || enforced[0].Peer != "cara" || enforced[1].Peer != "cara" || enforced[0].ReceiptKey() == askLedger {
		t.Fatalf("membership change after restart: %+v", enforced)
	}
	child := control.Child{Addressed: control.Addressed{Resource: "worker", Action: "agent.ask"}, Sender: "cara", GrantGroup: "team"}
	if !a.needsApproval(child) {
		t.Fatal("group expansion skipped owner approval")
	}
	child.Action = "agent.handoff"
	if a.needsApproval(child) {
		t.Fatal("automatic group grant unexpectedly required approval")
	}
}

func TestTrayReanchorsOneWorkspaceOfferWithoutReplacingGrants(t *testing.T) {
	checkout, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init"}, {"remote", "add", "origin", "https://github.com/studio/fixture.git"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = checkout
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, output)
		}
	}
	socket := filepath.Join("/tmp", "ac-reanchor-"+newID()[:10]+".sock")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	commander := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		id := filepath.Base(req.URL.Path)
		if req.Method != http.MethodGet || filepath.Dir(req.URL.Path) != "/v1/runs" || (id != "old" && id != "new") {
			http.NotFound(w, req)
			return
		}
		state := "running"
		if id == "old" {
			state = "completed"
		}
		_ = json.NewEncoder(w).Encode(map[string]string{
			"id": id, "path": checkout, "client": "codex", "status": state, "coordinator_id": "coordinator",
		})
	})}
	go commander.Serve(ln)
	t.Cleanup(func() { commander.Close() })
	mux := http.NewServeMux()
	mux.HandleFunc("PUT /v1/resources/inbox", func(w http.ResponseWriter, req *http.Request) {
		var body map[string]json.RawMessage
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if string(body["workspace"]) != `"workspace"` || body["target"] != nil || body["workspaceAnchors"] != nil {
			t.Errorf("rebind changed the workspace or exposed local anchors: %s", body)
		}
	})
	relay := httptest.NewServer(mux)
	t.Cleanup(relay.Close)
	session := identity.Session{User: "alice", Device: "mac", ExpiresAt: time.Now().UTC().Add(time.Hour)}
	old := actions.Resource{ID: "inbox", Kind: "agent", Name: "Inbox", Workspace: "workspace", Target: "old"}
	grant := actions.Grant{Resource: "inbox", Peer: "bob", Action: "agent.handoff", ExpiresAt: session.ExpiresAt}
	a := &Agent{
		cfg:  Config{Dir: t.TempDir(), Relay: relay.URL, CommanderSocket: socket},
		http: relay.Client(), creds: credentials{Session: session},
		policy: localPolicy{Resources: []actions.Resource{old}, Grants: []actions.Grant{grant}},
	}
	if _, why := call(t, a.Handler(), "resource-update", input{ID: "inbox", Target: "new"}); why != "" {
		t.Fatalf("owner rebind failed: %s", why)
	}
	if err := a.loadPolicy(session.User); err != nil {
		t.Fatal(err)
	}
	want := old
	want.Target, want.WorkspaceAnchors = "new", "old"
	if !slices.Equal(a.policy.Resources, []actions.Resource{want}) || !slices.Equal(a.policy.Grants, []actions.Grant{grant}) {
		t.Fatalf("rebind did not persist one offer with its original grant: %#v", a.policy)
	}
}
