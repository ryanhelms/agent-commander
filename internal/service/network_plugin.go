package service

import (
	"bytes"
	"encoding/json"
	"io"
	"reflect"

	"agentcommander/internal/buildinfo"
	"agentcommander/internal/contributions"
	"agentcommander/internal/networkclient"
	"agentcommander/internal/operationtransport"
	"agentcommander/internal/plugins"
)

// The Go half of the Network system plugin: its service route. The
// composition root (system_plugins.go) calls this while NewWithTools builds
// the service; the route moved out of the service API core unchanged.

// registerNetworkRoutes adds the Network system plugin's route to the service
// mux, with the auth class it had in the API core.
func (s *service) registerNetworkRoutes(mux *routeMux, operations *operationRoutes) {
	owner := contributions.Owner{ID: networkPluginID, Version: buildinfo.Current(), System: true}
	operations.registerDevice(owner, networkclient.ThreadBinding(), networkOperationCompatible)
	mux.handle("GET /v1/network/coordinator", workerOnly(WorkerCoordinator), s.handleJSON(s.networkCoordinator))
}

// The feature's immutable compiled binding and registered descriptor must
// agree. This validates metadata, not the remote device's authorization.
func networkOperationCompatible(binding operationtransport.DeviceBinding, op plugins.Operation) bool {
	if binding != networkclient.ThreadBinding() {
		return false
	}
	raw, err := json.Marshal(op)
	return err == nil && equalNetworkDescriptor(raw, networkclient.ThreadDescriptor())
}

// Preserve numeric literals when comparing future descriptor constraints.
func equalNetworkDescriptor(a, b []byte) bool {
	decode := func(raw []byte) (any, error) {
		d := json.NewDecoder(bytes.NewReader(raw))
		d.UseNumber()
		var value any
		if err := d.Decode(&value); err != nil {
			return nil, err
		}
		if err := d.Decode(new(any)); err != io.EOF {
			if err == nil {
				return nil, io.ErrUnexpectedEOF
			}
			return nil, err
		}
		return value, nil
	}
	left, err := decode(a)
	if err != nil {
		return false
	}
	right, err := decode(b)
	if err != nil {
		return false
	}
	return reflect.DeepEqual(left, right)
}
