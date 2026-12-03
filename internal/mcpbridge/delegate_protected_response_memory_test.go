package mcpbridge

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"agentcommander/internal/agentsoperations"
	"agentcommander/internal/localapi"
)

// This exercises the shared MCP result adapter in memory. The registered tool
// and transport are exercised separately in the retained combined candidate.
func TestProtectedDelegateMCPResponseMemory(t *testing.T) {
	for _, body := range []string{`{}`, `{"id":"sensitive-worker"}`, `{"receipt":"sensitive-receipt"}`, "null", "{", ""} {
		failure := agentsoperations.ValidateProtectedDelegateResponse(json.RawMessage(body))
		result, structured, err := textResult(nil, failure)
		if result != nil || structured != nil || err != failure || err == nil ||
			!strings.Contains(err.Error(), "outcome is unknown") || !strings.Contains(err.Error(), "reconcile before retrying") ||
			strings.Contains(err.Error(), "sensitive") {
			t.Fatalf("unexpected protected response was exposed: result=%+v structured=%+v err=%v", result, structured, err)
		}
	}
	for _, code := range []int{403, 503} {
		refusal := &localapi.ResponseError{StatusCode: code}
		result, structured, err := textResult(nil, refusal)
		var status *localapi.ResponseError
		if result != nil || structured != nil || err != refusal || !errors.As(err, &status) || status.StatusCode != code {
			t.Fatalf("HTTP refusal changed: %+v %+v %v", result, structured, err)
		}
	}
}
