package networkclient

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	"agentcommander/internal/argumentdigest"
	"github.com/google/jsonschema-go/jsonschema"
	segmentjson "github.com/segmentio/encoding/json"
)

type SubmitTarget struct {
	Resource string         `json:"resource" jsonschema:"resource ID returned by discovery"`
	Action   string         `json:"action" jsonschema:"exact action permitted on the resource"`
	Payload  map[string]any `json:"payload" jsonschema:"arguments matching actionContracts[action].payloadSchema returned by discovery"`
}
type Submit struct {
	ID      string         `json:"id" jsonschema:"stable operation ID used for retries of the same intent and for receipt lookup"`
	Targets []SubmitTarget `json:"targets" jsonschema:"one entry per intended resource and action"`
}

// BindSubmit preserves dynamic numbers while retaining the existing
// typed envelope and sorted map encoding used by the device journal. Refuse
// exact duplicate names and invalid Unicode; preserve case-distinct payload map
// names. It checks the schema inferred by the MCP SDK. Action-specific
// typed-field ambiguity is the receiver's responsibility. This does not
// authorize a submit.
func BindSubmit(raw json.RawMessage) (Submit, error) {
	var in Submit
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
	if !sdkDepthOK(raw) {
		return in, errors.New("invalid network submission arguments")
	}
	resolved, err := submitSchema()
	if err != nil {
		return in, err
	}
	var projected any = make(map[string]any)
	projection := segmentjson.NewDecoder(bytes.NewReader(raw))
	projection.DontMatchCaseInsensitiveStructFields()
	if err := projection.Decode(&projected); err != nil {
		return in, errors.New("invalid network submission arguments")
	}
	if err := resolved.ApplyDefaults(&projected); err != nil {
		return in, errors.New("invalid network submission arguments")
	}
	if err := resolved.Validate(&projected); err != nil {
		return in, errors.New("invalid network submission arguments")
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

// The SDK caps the whole JSON-RPC frame at 1,000 containers. Its outer
// request and params objects consume two levels before the arguments.
func sdkDepthOK(raw []byte) bool {
	depth := 0
	inString := false
	escaped := false
	for _, b := range raw {
		if inString {
			if escaped {
				escaped = false
			} else if b == '\\' {
				escaped = true
			} else if b == '"' {
				inString = false
			}
			continue
		}
		switch b {
		case '"':
			inString = true
		case '{', '[':
			depth++
			if depth > 998 {
				return false
			}
		case '}', ']':
			depth--
		}
	}
	return true
}

var submitSchema = sync.OnceValues(func() (*jsonschema.Resolved, error) {
	schema, err := jsonschema.For[Submit](&jsonschema.ForOptions{})
	if err != nil {
		return nil, err
	}
	return schema.Resolve(&jsonschema.ResolveOptions{ValidateDefaults: true})
})

// SubmitAttemptError reports that an attempted submission may have been
// accepted. It never retries; the caller's ID addresses the existing receipt.
func SubmitAttemptError(id string, err error) error {
	return fmt.Errorf("network submission %q may have occurred; check with agentctl network-receipt or commander_network_receipt using this ID: %w", id, err)
}
