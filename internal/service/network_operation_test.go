package service

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"agentcommander/internal/buildinfo"
	"agentcommander/internal/contributions"
	"agentcommander/internal/networkclient"
	"agentcommander/internal/operationtransport"
	"agentcommander/internal/plugins"
)

func TestNetworkDeviceBindingUsesContributionWithoutServiceRoute(t *testing.T) {
	f := newFixture(t)
	routes, problems := OperationBindings(f.api)
	if len(problems) != 0 || len(routes) != 1 || routes[0].Owner != agentsPluginID {
		t.Fatalf("service-only view: %+v %v", routes, problems)
	}
	devices, problems := DeviceOperationBindings(f.api)
	if len(problems) != 0 || len(devices) != 1 {
		t.Fatalf("device view: %+v %v", devices, problems)
	}
	b := devices[0]
	if b.Owner != networkPluginID || b.OwnerVersion != buildinfo.Current() || b.Operation.ID != networkclient.ThreadOperationID || b.Operation.Version != 1 || b.Target != "POST /coordinator/thread" {
		t.Fatalf("device binding: %+v", b)
	}
	if slices.ContainsFunc(routes, func(r OperationBinding) bool { return r.Operation.ID == networkclient.ThreadOperationID }) {
		t.Fatal("device binding appeared as service route")
	}
	if _, problems := DeviceOperationBindings(http.NotFoundHandler()); len(problems) == 0 {
		t.Fatal("unknown handler accepted")
	}
}
func TestNetworkDeviceBindingsFailClosedAcrossTransports(t *testing.T) {
	f := newFixture(t)
	h := f.api.(*operationHandler)
	snap := h.contributions.Snapshot()
	original := h.operations.devices[0]
	for _, tc := range []struct {
		name   string
		mutate func(*operationRoutes)
	}{
		{"missing", func(o *operationRoutes) { o.devices = nil }},
		{"duplicate device", func(o *operationRoutes) { o.devices = append(o.devices, original) }},
		{"duplicate across transports", func(o *operationRoutes) {
			o.routes = append(o.routes, operationRoute{owner: original.owner, id: networkclient.ThreadOperationID, version: 1, pattern: "GET /v1/network/coordinator"})
		}},
		{"wrong owner", func(o *operationRoutes) { o.devices[0].owner.ID = "commander.agents" }},
		{"wrong owner version", func(o *operationRoutes) { o.devices[0].owner.Version = "wrong" }},
		{"not system", func(o *operationRoutes) { o.devices[0].owner.System = false }},
		{"wrong verb", func(o *operationRoutes) {
			o.devices[0].binding = operationtransport.NewDeviceBinding(networkclient.ThreadOperationID, 1, "online")
		}},
		{"wrong version", func(o *operationRoutes) {
			o.devices[0].binding = operationtransport.NewDeviceBinding(networkclient.ThreadOperationID, 2, "thread")
		}},
		{"wrong id", func(o *operationRoutes) {
			o.devices[0].binding = operationtransport.NewDeviceBinding("commander.network.other", 1, "thread")
		}},
		{"missing checker", func(o *operationRoutes) { o.devices[0].accepts = nil }},
		{"zero binding", func(o *operationRoutes) { o.devices[0].binding = operationtransport.DeviceBinding{} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := &operationRoutes{routes: slices.Clone(h.operations.routes), devices: slices.Clone(h.operations.devices)}
			tc.mutate(o)
			routes, devices, problems := o.verifiedAll(snap)
			if len(devices) != 0 || len(problems[networkPluginID]) == 0 {
				t.Fatalf("accepted device: %+v %v", devices, problems)
			}
			if !slices.ContainsFunc(routes, func(b OperationBinding) bool { return b.Owner == agentsPluginID }) {
				t.Fatal("unrelated service binding disappeared")
			}
		})
	}
}
func TestDeviceThirdPartySpoofCannotBind(t *testing.T) {
	f := newFixture(t)
	h := f.api.(*operationHandler)
	snap := h.contributions.Snapshot()
	// Even a forged compiled registration for a third-party owner cannot turn
	// that owner's descriptive contribution into an executable binding.
	third := contributions.Owner{ID: "acme.example", Version: "1.0.0"}
	raw := strings.Replace(string(networkclient.ThreadDescriptor()), networkclient.ThreadOperationID, "acme.example.thread", 1)
	if _, err := h.contributions.Put(third, map[string][]json.RawMessage{"operations.entries": {json.RawMessage(raw)}}); err != nil {
		t.Fatal(err)
	}
	snap = h.contributions.Snapshot()
	o := &operationRoutes{routes: slices.Clone(h.operations.routes), devices: slices.Clone(h.operations.devices)}
	o.registerDevice(third, operationtransport.NewDeviceBinding("acme.example.thread", 1, "online"), func(operationtransport.DeviceBinding, plugins.Operation) bool { return true })
	_, devices, problems := o.verifiedAll(snap)
	if len(devices) != 1 || devices[0].Owner != networkPluginID || len(problems[third.ID]) == 0 {
		t.Fatalf("third party binding accepted: %+v %v", devices, problems)
	}
}

func TestNetworkDeviceRejectsChangedDescriptor(t *testing.T) {
	f := newFixture(t)
	h := f.api.(*operationHandler)
	owner := contributions.Owner{ID: networkPluginID, Version: buildinfo.Current(), System: true}
	changed := strings.Replace(string(networkclient.ThreadDescriptor()), `"text":{"type":"string"}`, `"other":{"type":"string"}`, 1)
	if changed == string(networkclient.ThreadDescriptor()) {
		t.Fatal("fixture failed to alter descriptor")
	}
	if _, err := h.contributions.Put(owner, map[string][]json.RawMessage{"operations.entries": {json.RawMessage(changed)}}); err != nil {
		t.Fatal(err)
	}
	devices, problems := DeviceOperationBindings(f.api)
	if len(devices) != 0 || len(problems[networkPluginID]) == 0 {
		t.Fatalf("changed descriptor accepted: %+v %v", devices, problems)
	}
}

func TestNetworkDescriptorEqualityPreservesNumberAndSingleDocument(t *testing.T) {
	for _, pair := range [][2]string{
		{`{"bound":9007199254740992}`, `{"bound":9007199254740993}`},
		{`{"bound":1} {}`, `{"bound":1}`},
	} {
		if equalNetworkDescriptor([]byte(pair[0]), []byte(pair[1])) {
			t.Fatalf("accepted different descriptor %q", pair)
		}
	}
}

func TestNetworkDeviceRejectsDuplicateSchemaMemberBeforeDecode(t *testing.T) {
	f := newFixture(t)
	h := f.api.(*operationHandler)
	owner := contributions.Owner{ID: networkPluginID, Version: buildinfo.Current(), System: true}
	raw := string(networkclient.ThreadDescriptor())
	changed := strings.Replace(raw, `"type":"string"`, `"type":"number","\u0074ype":"string"`, 1)
	if changed == raw {
		t.Fatal("fixture failed to alter descriptor")
	}
	if _, err := h.contributions.Put(owner, map[string][]json.RawMessage{"operations.entries": {json.RawMessage(changed)}}); err != nil {
		t.Fatal(err)
	}
	devices, problems := DeviceOperationBindings(f.api)
	if len(devices) != 0 || len(problems[networkPluginID]) == 0 {
		t.Fatalf("ambiguous original descriptor accepted: %+v %v", devices, problems)
	}
}

func TestNetworkDeviceRejectsCaseAliasSchemaKeyword(t *testing.T) {
	f := newFixture(t)
	h := f.api.(*operationHandler)
	owner := contributions.Owner{ID: networkPluginID, Version: buildinfo.Current(), System: true}
	raw := string(networkclient.ThreadDescriptor())
	changed := strings.Replace(raw, `"type":"string"`, `"type":"string","Type":"string"`, 1)
	if changed == raw {
		t.Fatal("fixture failed to alter descriptor")
	}
	if _, err := h.contributions.Put(owner, map[string][]json.RawMessage{"operations.entries": {json.RawMessage(changed)}}); err != nil {
		t.Fatal(err)
	}
	devices, problems := DeviceOperationBindings(f.api)
	if len(devices) != 0 || len(problems[networkPluginID]) == 0 {
		t.Fatalf("case-alias descriptor accepted: %+v %v", devices, problems)
	}
}

func TestSystemRegistryRejectsOversizedOperationContribution(t *testing.T) {
	f := newFixture(t)
	h := f.api.(*operationHandler)
	owner := contributions.Owner{ID: networkPluginID, Version: buildinfo.Current(), System: true}
	base := string(networkclient.ThreadDescriptor())
	for _, tc := range []struct {
		name    string
		padding int
		valid   bool
	}{{"small", 64, true}, {"oversized", 64 << 10, false}} {
		t.Run(tc.name, func(t *testing.T) {
			value := strings.Replace(base, `"input_schema":{"type":"object"`, `"input_schema":{"x-pad":"`+strings.Repeat("x", tc.padding)+`","type":"object"`, 1)
			if value == base {
				t.Fatal("fixture failed to add schema data")
			}
			if _, err := h.contributions.Put(owner, map[string][]json.RawMessage{"operations.entries": {json.RawMessage(value)}}); err != nil {
				t.Fatal(err)
			}
			entries, problems := plugins.Operations(h.contributions.Snapshot())
			found := slices.ContainsFunc(entries, func(v plugins.OperationContribution) bool { return v.Owner == networkPluginID })
			if found != tc.valid || (len(problems[networkPluginID]) == 0) != tc.valid {
				t.Fatalf("valid=%t found=%t problems=%v", tc.valid, found, problems)
			}
		})
	}
}
