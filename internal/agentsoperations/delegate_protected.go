package agentsoperations

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"unicode/utf8"

	"agentcommander.network/hostkit/argumentdigest"
	"agentcommander/internal/localapi"
)

// ProtectedDelegateRequest constructs only the protected request. It does not
// establish caller authority or promise that protected execution is available.
func ProtectedDelegateRequest(parent string, in DelegateInput) (map[string]string, error) {
	for _, value := range []string{parent, in.Name, in.Task, in.Client, in.Host, in.Kind, in.Key} {
		if !utf8.ValidString(value) {
			return nil, errors.New("protected delegation arguments must be valid UTF-8")
		}
	}
	if strings.TrimSpace(in.Name) == "" || strings.TrimSpace(in.Task) == "" {
		return nil, errors.New("name and task must be nonempty")
	}
	switch in.Kind {
	case "", "research", "review", "coding":
	default:
		return nil, errors.New("invalid delegation kind")
	}
	if len(in.Key) > 256 {
		return nil, errors.New("idempotency key exceeds 256 bytes")
	}
	request := delegateRequest(parent, in, false)
	if parent == "" {
		delete(request, "parent_id")
	}
	return request, nil
}

const protectedDelegateBodyLimit = 1 << 20

// ProtectedDelegateBody bounds the exact JSON bytes used for this request.
// It does not establish that the service will accept or authorize the call.
func ProtectedDelegateBody(parent string, in DelegateInput) (localapi.PreparedJSON, error) {
	var empty localapi.PreparedJSON
	remaining := protectedDelegateBodyLimit
	for _, value := range []string{parent, in.Name, in.Task, in.Client, in.Host, in.Kind, in.Key} {
		if len(value) > remaining {
			return empty, errors.New("protected delegation request exceeds 1 MiB; no request sent")
		}
		remaining -= len(value)
	}
	request, err := ProtectedDelegateRequest(parent, in)
	if err != nil {
		return empty, err
	}
	raw, err := json.Marshal(request)
	if err != nil {
		return empty, err
	}
	if len(raw) > protectedDelegateBodyLimit {
		return empty, errors.New("protected delegation request exceeds 1 MiB; no request sent")
	}
	return localapi.NewPreparedJSON(raw)
}

// ValidateProtectedArguments checks the raw MCP arguments before their decoded
// struct can lose unknown, case-variant, duplicate, null, or non-string fields.
func ValidateProtectedArguments(raw json.RawMessage) error {
	if err := argumentdigest.ValidateNetworkObject(raw); err != nil {
		return errors.New("invalid protected delegation argument JSON")
	}
	allowed := map[string]bool{"name": true, "task": true, "client": true, "host": true, "kind": true, "idempotency_key": true}
	dec := json.NewDecoder(bytes.NewReader(raw))
	token, err := dec.Token()
	if err != nil || token != json.Delim('{') {
		return errors.New("expected a protected delegation argument object")
	}
	seen := map[string]bool{}
	for dec.More() {
		token, err = dec.Token()
		key, ok := token.(string)
		if err != nil || !ok || !allowed[key] || seen[key] {
			return errors.New("unknown or duplicate protected delegation argument")
		}
		seen[key] = true
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return fmt.Errorf("invalid %s: %w", key, err)
		}
		var str string
		if bytes.Equal(bytes.TrimSpace(value), []byte("null")) || json.Unmarshal(value, &str) != nil {
			return fmt.Errorf("%s must be a string", key)
		}
	}
	if token, err = dec.Token(); err != nil || token != json.Delim('}') {
		return errors.New("invalid protected delegation arguments")
	}
	if _, err := dec.Token(); err != io.EOF {
		return errors.New("trailing protected delegation arguments")
	}
	if !seen["name"] || !seen["task"] {
		return errors.New("name and task are required")
	}
	return nil
}

// validProtectedRunPath accepts exactly the canonical path built with
// localapi.Segment. A query, fragment or extra path segment must not redirect
// the protected suffix to a different service operation.
func validProtectedRunPath(runPath string) bool {
	const prefix = "/v1/runs/"
	if !strings.HasPrefix(runPath, prefix) {
		return false
	}
	segment := strings.TrimPrefix(runPath, prefix)
	runID, err := url.PathUnescape(segment)
	if err != nil || !utf8.ValidString(runID) {
		return false
	}
	canonical, err := localapi.Segment(runID)
	return err == nil && canonical == segment
}

// DelegateProtected sends one request, never falling back to legacy workers.
func DelegateProtected(ctx context.Context, client *localapi.Client, runPath, parent string, in DelegateInput) (json.RawMessage, error) {
	if !validProtectedRunPath(runPath) {
		return nil, errors.New("invalid protected delegation run path; no request sent")
	}
	request, err := ProtectedDelegateBody(parent, in)
	if err != nil {
		return nil, err
	}
	result, err := client.DoOnceWithRefusal(ctx, "POST", runPath+ProtectedDelegateRouteSuffix, request, ProtectedDelegateRefusal())
	if err != nil {
		return nil, err
	}
	if err := ValidateProtectedDelegateResponse(result); err != nil {
		return nil, err
	}
	return result, nil
}

// ProtectedDelegateRefusal describes only the current fixed service response.
// Matching it is not authentication or evidence that no effect occurred.
func ProtectedDelegateRefusal() localapi.FixedRefusal {
	return localapi.FixedRefusal{StatusCode: http.StatusServiceUnavailable, Body: "{\"error\":\"protected execution is unavailable\"}\n", Message: "protected execution is unavailable"}
}

// ValidateProtectedDelegateResponse refuses all successful HTTP responses
// until a protected worker and receipt contract exists. A peer may have acted;
// the result is uncertain, and the response body must not be disclosed.
func ValidateProtectedDelegateResponse(_ json.RawMessage) error {
	return errors.New("unexpected protected delegation response; outcome is unknown, reconcile before retrying")
}
