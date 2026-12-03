// Package operationtransport describes compiled device-client bindings. It
// does not register a remote handler or authorize a caller.
package operationtransport

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
)

// DeviceTransport is the existing coordinator device client, which forwards
// caller credentials for independent device and service verification.
type DeviceTransport interface {
	PostDevice(context.Context, string, json.RawMessage) (json.RawMessage, error)
}

// DeviceBinding carries one immutable, compiled client dispatch target. Its
// target is descriptive; a remote device may be unavailable or reject access.
type DeviceBinding struct {
	id      string
	version int
	verb    string
}

var operationID = regexp.MustCompile(`^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)+$`)
var deviceVerb = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// NewDeviceBinding is intended for compiled system feature registration.
// Runtime third-party contributions cannot install executable bindings.
func NewDeviceBinding(id string, version int, verb string) DeviceBinding {
	return DeviceBinding{id: id, version: version, verb: verb}
}
func (b DeviceBinding) Valid() bool {
	return len(b.id) <= 64 && operationID.MatchString(b.id) && b.version > 0 && deviceVerb.MatchString(b.verb)
}
func (b DeviceBinding) ID() string   { return b.id }
func (b DeviceBinding) Version() int { return b.version }

// Target and Invoke derive from the same private verb, preventing metadata
// changes from retargeting the compiled invocation independently.
func (b DeviceBinding) Target() string {
	if !b.Valid() {
		return ""
	}
	return "POST /coordinator/" + b.verb
}
func (b DeviceBinding) Invoke(ctx context.Context, transport DeviceTransport, raw json.RawMessage) (json.RawMessage, error) {
	if !b.Valid() || transport == nil {
		return nil, errors.New("invalid compiled device binding")
	}
	return transport.PostDevice(ctx, b.verb, raw)
}
