package service

import (
	"fmt"
	"net/http"

	"agentcommander/internal/contributions"
	"agentcommander/internal/operationtransport"
	"agentcommander/internal/plugins"
	pluginapi "agentcommander/plugin-api"
)

// OperationBinding is a verified association between a system plugin's
// description and a registered service route. It neither dispatches nor grants
// authority. Device-client bindings use a separate view.
type OperationBinding struct {
	Owner        string            `json:"owner"`
	OwnerVersion string            `json:"owner_version"`
	Operation    plugins.Operation `json:"operation"`
	Route        string            `json:"route"`
}

// DeviceOperationBinding describes a compiled client binding, not a verified
// remote device handler, policy decision, or authorization grant.
type DeviceOperationBinding struct {
	Owner        string            `json:"owner"`
	OwnerVersion string            `json:"owner_version"`
	Operation    plugins.Operation `json:"operation"`
	Target       string            `json:"target"`
}
type operationRoute struct {
	owner   contributions.Owner
	id      string
	version int
	pattern string
}
type operationDevice struct {
	owner   contributions.Owner
	binding operationtransport.DeviceBinding
	accepts func(operationtransport.DeviceBinding, plugins.Operation) bool
}
type operationRoutes struct {
	routes  []operationRoute
	devices []operationDevice
}

func (o *operationRoutes) handle(mux *routeMux, owner contributions.Owner, id string, version int, pattern string, auth routeAuth, handler http.HandlerFunc) {
	mux.handle(pattern, auth, handler)
	o.routes = append(o.routes, operationRoute{owner: owner, id: id, version: version, pattern: pattern})
}

// registerDevice is private to the compiled system composition. Descriptors
// and third-party contributions cannot install an executable client binding.
func (o *operationRoutes) registerDevice(owner contributions.Owner, binding operationtransport.DeviceBinding, accepts func(operationtransport.DeviceBinding, plugins.Operation) bool) {
	o.devices = append(o.devices, operationDevice{owner: owner, binding: binding, accepts: accepts})
}

// verifiedAll performs a single fail-closed join across transport classes.
func (o *operationRoutes) verifiedAll(snapshot pluginapi.ContributionSnapshot) ([]OperationBinding, []DeviceOperationBinding, map[string][]string) {
	operations, problems := plugins.Operations(snapshot)
	type key struct {
		id      string
		version int
	}
	routes := map[key][]operationRoute{}
	devices := map[key][]operationDevice{}
	byRoute := map[string]int{}
	byTarget := map[string]int{}
	for _, v := range o.routes {
		k := key{v.id, v.version}
		routes[k] = append(routes[k], v)
		byRoute[v.pattern]++
	}
	for _, v := range o.devices {
		k := key{v.binding.ID(), v.binding.Version()}
		devices[k] = append(devices[k], v)
		byTarget[v.binding.Target()]++
	}
	seen := map[key]bool{}
	var verified []OperationBinding
	var deviceVerified []DeviceOperationBinding
	for _, c := range operations {
		entry := c.Entry
		k := key{entry.ID, entry.Version}
		seen[k] = true
		if !c.System {
			problems[c.Owner] = append(problems[c.Owner], fmt.Sprintf("operation %s version %d: third-party binding is not supported", entry.ID, entry.Version))
			continue
		}
		rs, ds := routes[k], devices[k]
		if len(rs)+len(ds) != 1 {
			problems[c.Owner] = append(problems[c.Owner], fmt.Sprintf("operation %s version %d: expected one compiled binding, found %d", entry.ID, entry.Version, len(rs)+len(ds)))
			continue
		}
		if len(rs) == 1 {
			r := rs[0]
			if !r.owner.System || r.owner.ID != c.Owner || r.owner.Version != c.OwnerVersion || r.pattern == "" || byRoute[r.pattern] != 1 {
				problems[c.Owner] = append(problems[c.Owner], fmt.Sprintf("operation %s version %d: route binding owner, version or route is incompatible", entry.ID, entry.Version))
				continue
			}
			verified = append(verified, OperationBinding{Owner: c.Owner, OwnerVersion: c.OwnerVersion, Operation: entry, Route: r.pattern})
			continue
		}
		d := ds[0]
		target := d.binding.Target()
		if !d.owner.System || d.owner.ID != c.Owner || d.owner.Version != c.OwnerVersion || !d.binding.Valid() || d.accepts == nil || !d.accepts(d.binding, entry) || target == "" || byTarget[target] != 1 {
			problems[c.Owner] = append(problems[c.Owner], fmt.Sprintf("operation %s version %d: device-client binding owner, version or target is incompatible", entry.ID, entry.Version))
			continue
		}
		deviceVerified = append(deviceVerified, DeviceOperationBinding{Owner: c.Owner, OwnerVersion: c.OwnerVersion, Operation: entry, Target: target})
	}
	for k, rs := range routes {
		if !seen[k] {
			for _, r := range rs {
				problems[r.owner.ID] = append(problems[r.owner.ID], fmt.Sprintf("operation %s version %d: route binding has no valid description", k.id, k.version))
			}
		}
	}
	for k, ds := range devices {
		if !seen[k] {
			for _, d := range ds {
				problems[d.owner.ID] = append(problems[d.owner.ID], fmt.Sprintf("operation %s version %d: device-client binding has no valid description", k.id, k.version))
			}
		}
	}
	return verified, deviceVerified, problems
}
func (o *operationRoutes) verified(snapshot pluginapi.ContributionSnapshot) ([]OperationBinding, map[string][]string) {
	routes, _, problems := o.verifiedAll(snapshot)
	return routes, problems
}

type operationHandler struct {
	*routeMux
	operations    *operationRoutes
	contributions *contributions.Registry
}

// OperationBindings remains the service-route-only view.
func OperationBindings(handler http.Handler) ([]OperationBinding, map[string][]string) {
	h, ok := handler.(*operationHandler)
	if !ok {
		return nil, map[string][]string{"commander.operations": {"operation bindings unavailable for this handler"}}
	}
	return h.operations.verified(h.contributions.Snapshot())
}

// DeviceOperationBindings reports compiled client bindings only; it does not
// establish remote support or authorize use.
func DeviceOperationBindings(handler http.Handler) ([]DeviceOperationBinding, map[string][]string) {
	h, ok := handler.(*operationHandler)
	if !ok {
		return nil, map[string][]string{"commander.operations": {"operation bindings unavailable for this handler"}}
	}
	_, devices, problems := h.operations.verifiedAll(h.contributions.Snapshot())
	return devices, problems
}
