package agentsoperations

import (
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
)

// DelegateOption describes a CLI flag derived from the versioned operation.
// Default is the parser default, not the service's effective launch default.
type DelegateOption struct {
	Field   string
	Name    string
	Default string
}

// DelegateOptions rejects descriptor shapes the current CLI adapter cannot
// represent. It does not enforce the descriptor's kind enum; the service owns
// validation and remains the authoritative source of effective defaults.
func DelegateOptions(raw json.RawMessage) ([]DelegateOption, error) {
	return delegateOptionsForInput(raw, reflect.TypeOf(DelegateInput{}))
}

// These are the fields populated by the current CLI and forwarded by
// delegateRequest. A newly added input field requires an explicit adapter
// implementation before the descriptor can advertise it as a CLI option.
var delegateCLIFields = map[string]bool{
	"name": true, "task": true, "client": true, "host": true,
	"kind": true, "idempotency_key": true,
}

func delegateOptionsForInput(raw json.RawMessage, inputType reflect.Type) ([]DelegateOption, error) {
	invalid := errors.New("delegation descriptor is incompatible with CLI options")
	var op struct {
		ID      string `json:"id"`
		Version int    `json:"version"`
		Input   struct {
			Type       string   `json:"type"`
			Required   []string `json:"required"`
			Properties map[string]struct {
				Type    string          `json:"type"`
				Default json.RawMessage `json:"default"`
			} `json:"properties"`
		} `json:"input_schema"`
	}
	if json.Unmarshal(raw, &op) != nil || op.ID != DelegateID || op.Version != DelegateVersion || op.Input.Type != "object" {
		return nil, invalid
	}
	required := slices.Clone(op.Input.Required)
	slices.Sort(required)
	if !slices.Equal(required, []string{"name", "run_id", "task"}) {
		return nil, invalid
	}
	fields := map[string]bool{"run_id": true, "parent_id": true}
	if inputType.Kind() != reflect.Struct || inputType.NumField() != len(delegateCLIFields) {
		return nil, invalid
	}
	for i := 0; i < inputType.NumField(); i++ {
		field := inputType.Field(i)
		name := strings.Split(field.Tag.Get("json"), ",")[0]
		if field.Type.Kind() != reflect.String || !delegateCLIFields[name] || fields[name] {
			return nil, invalid
		}
		fields[name] = true
	}
	if len(fields) != len(op.Input.Properties) {
		return nil, invalid
	}
	var result []DelegateOption
	names := map[string]bool{}
	for field, property := range op.Input.Properties {
		if !fields[field] || property.Type != "string" || property.Default != nil {
			return nil, invalid
		}
		if field == "run_id" || field == "parent_id" || field == "name" || field == "task" {
			continue
		}
		name := strings.ReplaceAll(field, "_", "-")
		if names[name] {
			return nil, invalid
		}
		names[name] = true
		result = append(result, DelegateOption{Field: field, Name: name})
	}
	slices.SortFunc(result, func(a, b DelegateOption) int { return strings.Compare(a.Name, b.Name) })
	return result, nil
}
