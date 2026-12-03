package mcpbridge

import (
	"bytes"
	"encoding/json"
	"errors"

	"agentcommander.network/hostkit/argumentdigest"
)

// decodeNetworkSubmit preserves dynamic numbers while retaining the existing
// typed envelope and sorted map encoding used by the device journal. Refuse
// exact duplicate names and invalid Unicode; preserve case-distinct payload map
// names. The SDK has checked the advertised envelope schema. Action-specific
// typed-field ambiguity is the receiver's responsibility. This does not
// authorize a submit.
func decodeNetworkSubmit(raw json.RawMessage) (networkSubmit, error) {
	var in networkSubmit
	if err := argumentdigest.ValidateNetworkObject(raw); err != nil {
		return in, errors.New("network submission arguments are ambiguous or exceed supported bounds")
	}
	// These objects bind to fixed Go structs. The opaque payload is deliberately
	// excluded: distinct case-sensitive map keys can name different files.
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(raw, &envelope); err != nil || !networkExactKeys(envelope, "id", "targets") {
		return in, errors.New("invalid network submission arguments")
	}
	var targets []map[string]json.RawMessage
	if err := json.Unmarshal(envelope["targets"], &targets); err != nil {
		return in, errors.New("invalid network submission arguments")
	}
	for _, target := range targets {
		if !networkExactKeys(target, "resource", "action", "payload") {
			return in, errors.New("invalid network submission arguments")
		}
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&in); err != nil {
		return in, errors.New("invalid network submission arguments")
	}
	return in, nil
}

func networkExactKeys(object map[string]json.RawMessage, names ...string) bool {
	if len(object) != len(names) {
		return false
	}
	for _, name := range names {
		if _, ok := object[name]; !ok {
			return false
		}
	}
	return true
}
