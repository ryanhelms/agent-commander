package plugins

import (
	"encoding/json"
	"fmt"
	"strings"

	"agentcommander/internal/argumentdigest"
	pluginapi "agentcommander/plugin-api"
	"github.com/google/jsonschema-go/jsonschema"
)

const OperationPoint = "operations.entries"

// Operation describes an operation but neither registers a handler nor grants
// authority to call it. A consuming adapter must bind it to its owner's actual
// handler and apply the handler's authorization checks.
type Operation struct {
	ID           string          `json:"id"`
	Version      int             `json:"version"`
	Description  string          `json:"description"`
	InputSchema  json.RawMessage `json:"input_schema"`
	ResultSchema json.RawMessage `json:"result_schema"`
	ErrorSchema  json.RawMessage `json:"error_schema"`
	Authority    struct {
		Action string `json:"action"`
	} `json:"authority"`
	Retry    string `json:"retry"`
	Progress string `json:"progress"`
}

// OperationContribution retains the identity of the plugin that advertised
// an operation. A later binding step must verify that plugin's handler.
type OperationContribution struct {
	Owner, OwnerVersion string
	System              bool
	Entry               Operation
}

// Operations validates untrusted snapshot entries, including ownership and
// nested schemas. A duplicate ID and version makes every copy unavailable.
func Operations(snapshot pluginapi.ContributionSnapshot) ([]OperationContribution, map[string][]string) {
	problems := map[string][]string{}
	descriptor, err := pluginapi.Schema("operation-entry")
	if err != nil {
		problems["commander.operations"] = []string{fmt.Sprintf("load operation schema: %v", err)}
		return nil, problems
	}
	type key struct {
		id      string
		version int
	}
	var candidates []OperationContribution
	counts := map[key]int{}
	for _, c := range snapshot.Contributions {
		if c.Point != OperationPoint {
			continue
		}
		// Check the value supplied in this snapshot before this reader decodes
		// it. Registry snapshots contain compacted JSON; other upstream steps
		// may have decoded or re-encoded it already. The limit bounds this
		// reader's input, including system entries, not registration ingress.
		if len(c.Value) > maxManifestBytes || argumentdigest.ValidateNetworkObject(c.Value) != nil {
			problems[c.Owner] = append(problems[c.Owner], fmt.Sprintf("%s entry: invalid or oversized operation JSON", OperationPoint))
			continue
		}
		var document any
		var operation Operation
		err := json.Unmarshal(c.Value, &document)
		if err == nil {
			err = descriptor.Validate(document)
		}
		if err == nil {
			err = json.Unmarshal(c.Value, &operation)
		}
		if err == nil && (!pluginID.MatchString(c.Owner) || len(c.Owner) > 64 ||
			(operation.ID != c.Owner && !strings.HasPrefix(operation.ID, c.Owner+"."))) {
			err = fmt.Errorf("id %q must be in plugin %q's namespace", operation.ID, c.Owner)
		}
		if err == nil {
			for name, raw := range map[string]json.RawMessage{
				"input_schema": operation.InputSchema, "result_schema": operation.ResultSchema, "error_schema": operation.ErrorSchema,
			} {
				var schema jsonschema.Schema
				if err = json.Unmarshal(raw, &schema); err == nil {
					_, err = schema.Resolve(nil)
				}
				if err != nil {
					err = fmt.Errorf("%s must be a self-contained JSON schema: %w", name, err)
					break
				}
			}
		}
		if err != nil {
			problems[c.Owner] = append(problems[c.Owner], fmt.Sprintf("%s entry: %v", OperationPoint, err))
			continue
		}
		k := key{operation.ID, operation.Version}
		counts[k]++
		candidates = append(candidates, OperationContribution{Owner: c.Owner, OwnerVersion: c.OwnerVersion, System: c.System, Entry: operation})
	}
	var result []OperationContribution
	for _, candidate := range candidates {
		k := key{candidate.Entry.ID, candidate.Entry.Version}
		if counts[k] > 1 {
			problems[candidate.Owner] = append(problems[candidate.Owner], fmt.Sprintf("%s entry: duplicate id %q version %d", OperationPoint, k.id, k.version))
			continue
		}
		result = append(result, candidate)
	}
	return result, problems
}
