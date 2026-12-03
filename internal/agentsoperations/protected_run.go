package agentsoperations

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"agentcommander/internal/localapi"
)

const ProtectedRunPath = "/v1/protected-runs"
const protectedRunBodyLimit = 1 << 20

type ProtectedRunInput struct {
	ProjectID string
	Task      string
	Client    string
	Key       string
}

// ProtectedRunBody constructs only the refusal-route request. ProjectID is an
// opaque service value; no path or identity resolution occurs here.
func ProtectedRunBody(in ProtectedRunInput) (localapi.PreparedJSON, error) {
	var empty localapi.PreparedJSON
	remaining := protectedRunBodyLimit
	for _, value := range []string{in.ProjectID, in.Task, in.Client, in.Key} {
		if len(value) > remaining {
			return empty, errors.New("protected run request exceeds 1 MiB; no request sent")
		}
		remaining -= len(value)
		if !utf8.ValidString(value) {
			return empty, errors.New("protected run arguments must be valid UTF-8")
		}
	}
	if strings.TrimSpace(in.ProjectID) == "" || strings.TrimSpace(in.Task) == "" {
		return empty, errors.New("project ID and task must be nonempty")
	}
	if len(in.Key) > 256 {
		return empty, errors.New("idempotency key exceeds 256 bytes")
	}
	request := map[string]string{"project_id": in.ProjectID, "task": in.Task}
	if in.Client != "" {
		request["client"] = in.Client
	}
	if in.Key != "" {
		request["idempotency_key"] = in.Key
	}
	raw, err := json.Marshal(request)
	if err != nil {
		return empty, err
	}
	if len(raw) > protectedRunBodyLimit {
		return empty, errors.New("protected run request exceeds 1 MiB; no request sent")
	}
	return localapi.NewPreparedJSON(raw)
}

// The rule retains only a fixed feature-owned message. A match is not an
// authentication result or proof that the service performed no action.
func ProtectedRunRefusal() localapi.FixedRefusal {
	return localapi.FixedRefusal{StatusCode: http.StatusServiceUnavailable, Body: "{\"error\":\"protected execution is unavailable\"}\n", Message: "protected execution is unavailable"}
}

// No protected success/receipt contract exists. Do not disclose even valid 2xx
// results, which may reflect a mutation requiring reconciliation.
func ValidateProtectedRunResponse(_ json.RawMessage) error {
	return errors.New("unexpected protected run response; outcome is unknown, reconcile before retrying")
}
