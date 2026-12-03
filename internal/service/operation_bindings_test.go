package service

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"agentcommander/internal/agentsoperations"
	"agentcommander/internal/buildinfo"
	"agentcommander/internal/contributions"
	"agentcommander/internal/plugins"
	pluginapi "agentcommander/plugin-api"
)

func TestVerifiedOperationBindingUsesRegisteredHandler(t *testing.T) {
	f := newFixture(t)
	bindings, problems := OperationBindings(f.api)
	if len(problems) != 0 {
		t.Fatalf("operation discovery: %+v; problems %v", bindings, problems)
	}
	index := slices.IndexFunc(bindings, func(b OperationBinding) bool {
		return b.Operation.ID == "commander.agents.delegate" && b.Operation.Version == 1
	})
	if index < 0 {
		t.Fatal("delegate operation binding missing")
	}
	if b := bindings[index]; b.Owner != agentsPluginID || b.OwnerVersion != buildinfo.Current() ||
		b.Operation.Version != 1 || b.Route != "POST /v1/runs/{run}/workers" {
		t.Fatalf("unexpected operation binding: %+v", b)
	}
	if routes := Routes(f.api); !slices.ContainsFunc(routes, func(r Route) bool {
		return r.Pattern == bindings[index].Route && slices.Equal(r.Classes, []AuthClass{ClassOwner, ClassWorker}) && r.Worker == WorkerSelf
	}) {
		t.Fatal("verified operation does not preserve the registered route and admission")
	}
	parent := f.run()
	path := "/v1/runs/" + parent.RunID + "/workers"
	input := map[string]string{"name": "reader", "task": "review"}
	f.call(http.MethodPost, path, "invalid-token", input, http.StatusUnauthorized, "")
	body := f.call(http.MethodPost, path, parent.Token, input, http.StatusCreated, "")
	var receipt Worker
	if err := json.Unmarshal(body, &receipt); err != nil || receipt.ID == "" || receipt.ParentID != parent.ID {
		t.Fatalf("valid registered handler did not return its worker: %+v, %v", receipt, err)
	}
	input["parent_id"] = receipt.ID
	f.call(http.MethodPost, path, parent.Token, input, http.StatusForbidden, "")
}

func TestDelegationVersionsRetainTheirRoutesAndAdmission(t *testing.T) {
	f := newFixture(t)
	bindings, problems := OperationBindings(f.api)
	if len(problems) != 0 {
		t.Fatalf("operation discovery problems: %v", problems)
	}
	for _, tc := range []struct {
		version int
		route   string
	}{
		{agentsoperations.DelegateVersion, "POST /v1/runs/{run}/workers"},
		{agentsoperations.ProtectedDelegateVersion, "POST /v1/runs/{run}/delegations-v2"},
	} {
		t.Run(fmt.Sprint(tc.version), func(t *testing.T) {
			matches := 0
			for _, b := range bindings {
				if b.Operation.ID == agentsoperations.DelegateID && b.Operation.Version == tc.version {
					matches++
					if b.Owner != agentsPluginID || b.OwnerVersion != buildinfo.Current() || b.Route != tc.route {
						t.Errorf("unexpected binding: %+v", b)
					}
				}
			}
			if matches != 1 {
				t.Fatalf("got %d bindings for delegate version %d, want 1", matches, tc.version)
			}
			if !slices.ContainsFunc(Routes(f.api), func(r Route) bool {
				return r.Pattern == tc.route && slices.Equal(r.Classes, []AuthClass{ClassOwner, ClassWorker}) && r.Worker == WorkerSelf && !r.Hosted
			}) {
				t.Fatalf("route %s lacks its owner/WorkerSelf admission", tc.route)
			}
		})
	}
}

func TestOperationBindingsRejectIncompatibleRegistrations(t *testing.T) {
	snapshot := testPluginRoutes(t, t.TempDir()).contributions.Snapshot()
	good := operationRoute{owner: contributions.Owner{ID: agentsPluginID, Version: buildinfo.Current(), System: true},
		id: "commander.agents.delegate", version: 1, pattern: "POST /v1/runs/{run}/workers"}
	for _, tc := range []struct {
		name   string
		routes []operationRoute
	}{
		{"missing", nil},
		{"duplicate key", []operationRoute{good, good}},
		{"wrong owner", []operationRoute{{owner: contributions.Owner{ID: "commander.teams", Version: buildinfo.Current(), System: true}, id: good.id, version: good.version, pattern: good.pattern}}},
		{"wrong owner version", []operationRoute{{owner: contributions.Owner{ID: agentsPluginID, Version: "different", System: true}, id: good.id, version: good.version, pattern: good.pattern}}},
		{"wrong operation version", []operationRoute{{owner: good.owner, id: good.id, version: 3, pattern: good.pattern}}},
		{"not system", []operationRoute{{owner: contributions.Owner{ID: agentsPluginID, Version: buildinfo.Current()}, id: good.id, version: good.version, pattern: good.pattern}}},
		{"empty route", []operationRoute{{owner: good.owner, id: good.id, version: good.version}}},
		{"duplicate route", []operationRoute{good, {owner: good.owner, id: "commander.agents.other", version: 1, pattern: good.pattern}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bindings, problems := (&operationRoutes{routes: tc.routes}).verified(snapshot)
			if len(bindings) != 0 ||
				!slices.ContainsFunc(problems[agentsPluginID], func(p string) bool {
					return strings.Contains(p, fmt.Sprintf("operation %s version %d:", good.id, good.version))
				}) {
				t.Fatalf("incompatible registration advertised: %+v; problems %v", bindings, problems)
			}
		})
	}
}

func TestThirdPartyOperationIsMetadataOnly(t *testing.T) {
	f := newFixture(t)
	h := f.api.(*operationHandler)
	var entry plugins.Operation
	if err := json.Unmarshal(delegateOperation, &entry); err != nil {
		t.Fatal(err)
	}
	entry.ID = "acme.example.delegate"
	raw, err := json.Marshal(entry)
	if err != nil {
		t.Fatal(err)
	}
	owner := contributions.Owner{ID: "acme.example", Version: "1.0.0"}
	if _, err := h.contributions.Put(owner, map[string][]json.RawMessage{plugins.OperationPoint: {raw}}); err != nil {
		t.Fatal(err)
	}
	bindings, problems := OperationBindings(f.api)
	if !slices.ContainsFunc(bindings, func(b OperationBinding) bool {
		return b.Operation.ID == "commander.agents.delegate" && b.Owner == agentsPluginID
	}) ||
		slices.ContainsFunc(bindings, func(b OperationBinding) bool { return b.Owner == owner.ID }) || len(problems[owner.ID]) != 1 ||
		!strings.Contains(problems[owner.ID][0], "third-party binding is not supported") {
		t.Fatalf("third-party metadata was executable or not reported: %+v; %v", bindings, problems)
	}
	if !slices.ContainsFunc(h.contributions.Snapshot().Contributions, func(c pluginapi.Contribution) bool {
		return c.Owner == owner.ID && c.Point == plugins.OperationPoint
	}) {
		t.Fatal("valid third-party metadata disappeared from the descriptive registry")
	}
}

func TestOperationBindingsRejectThirdPartySpoof(t *testing.T) {
	snapshot := testPluginRoutes(t, t.TempDir()).contributions.Snapshot()
	thirdParty := pluginapi.Contribution{Point: plugins.OperationPoint, Owner: "acme.example", OwnerVersion: "1.0.0", Value: delegateOperation}
	snapshot.Contributions = append(snapshot.Contributions, thirdParty)
	good := operationRoute{owner: contributions.Owner{ID: agentsPluginID, Version: buildinfo.Current(), System: true},
		id: "commander.agents.delegate", version: 1, pattern: "POST /v1/runs/{run}/workers"}
	bindings, problems := (&operationRoutes{routes: []operationRoute{good}}).verified(snapshot)
	if len(bindings) != 1 || bindings[0].Owner != agentsPluginID || len(problems[thirdParty.Owner]) == 0 {
		t.Fatalf("third-party spoof affected verified bindings: %+v; %v", bindings, problems)
	}
	bindings, problems = OperationBindings(http.NotFoundHandler())
	if len(bindings) != 0 || len(problems) == 0 {
		t.Fatalf("unrecognized handler appeared available: %+v; %v", bindings, problems)
	}
}

func TestThirdPartyUnsupportedBindingDoesNotDegradePlugin(t *testing.T) {
	dir := t.TempDir()
	entry := strings.Replace(string(delegateOperation), "commander.agents.delegate", "acme.example.delegate", 1)
	installManifest(t, dir, fmt.Sprintf(`{"schema":2,"id":"acme.example","version":"1.0.0","api":"1","name":"Example",
		"extension_points":[{"id":"acme.example.labels","version":1,"schema":{"type":"object"}}],
		"contributes":{"operations.entries":[%s],"acme.example.labels":[{"name":"unrelated"}]}}`, entry))
	handler, err := New(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/v1/plugins", nil))
	var report PluginList
	if err := json.Unmarshal(w.Body.Bytes(), &report); err != nil || w.Code != http.StatusOK {
		t.Fatalf("plugin report failed: %s (%v)", w.Body.String(), err)
	}
	found := false
	for _, plugin := range report.Plugins {
		if plugin.ID == "acme.example" {
			found = true
			if plugin.Problem != "" || plugin.State == plugins.StateDegraded {
				t.Fatalf("valid metadata degraded plugin: %+v", plugin)
			}
		}
	}
	if !found {
		t.Fatalf("plugin missing from report: %+v", report.Plugins)
	}
	snapshot := handler.(*operationHandler).contributions.Snapshot()
	if !slices.ContainsFunc(snapshot.Contributions, func(c pluginapi.Contribution) bool {
		return c.Owner == "acme.example" && c.Point == "acme.example.labels"
	}) {
		t.Fatal("unrelated valid contribution disappeared")
	}
	bindings, problems := OperationBindings(handler)
	if slices.ContainsFunc(bindings, func(b OperationBinding) bool { return b.Owner == "acme.example" }) ||
		len(problems["acme.example"]) != 1 || !strings.Contains(problems["acme.example"][0], "third-party binding is not supported") {
		t.Fatalf("unsupported third-party binding was not isolated: %+v; %v", bindings, problems)
	}
}
