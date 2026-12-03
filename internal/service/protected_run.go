package service

import (
	"encoding/json"
	"net/http"
	"strings"

	"agentcommander.network/hostkit/argumentdigest"
)

// protectedRunHandler is an explicit refusal-only route. It neither resolves
// a project nor looks up a receipt, changes state, runs hooks, or launches a
// worker. An owner socket request does not establish protected authority.
func (s *service) protectedRunHandler() http.HandlerFunc {
	next := s.handleJSON(protectedRun)
	return func(w http.ResponseWriter, r *http.Request) {
		if err := protectedRunHeaders(r.Header); err != nil {
			respondError(w, err)
			return
		}
		next(w, r)
	}
}

// routeMux accepts only the owner class, but synthetic requests can have
// noncanonical map keys. Check before body I/O and again at dispatch so a
// body reader cannot disguise a credential, device or header retry key.
func protectedRunHeaders(headers http.Header) error {
	for name := range headers {
		if strings.EqualFold(name, "Authorization") || strings.EqualFold(name, deviceHeader) {
			return denied()
		}
	}
	for name := range headers {
		if strings.EqualFold(name, "Idempotency-Key") {
			return bad("Idempotency-Key header is not accepted")
		}
	}
	return nil
}

func protectedRun(r *http.Request, actor string) (outcome, error) {
	if err := protectedRunHeaders(r.Header); err != nil {
		return outcome{}, err
	}
	if actor != "" {
		return outcome{}, denied()
	}
	raw, _ := r.Context().Value(bodyKey{}).([]byte)
	if err := argumentdigest.ValidateNetworkObject(raw); err != nil {
		return outcome{}, bad("expected a valid protected run object")
	}
	var members map[string]json.RawMessage
	if err := json.Unmarshal(raw, &members); err != nil {
		return outcome{}, bad("expected a valid protected run object")
	}
	values := make(map[string]string, len(members))
	for key, rawValue := range members {
		switch key {
		case "project_id", "task", "client", "idempotency_key":
		default:
			return outcome{}, bad("invalid protected run field")
		}
		if len(rawValue) == 0 || rawValue[0] != '"' {
			return outcome{}, bad("invalid protected run field")
		}
		var value string
		if err := json.Unmarshal(rawValue, &value); err != nil {
			return outcome{}, bad("invalid protected run field")
		}
		values[key] = value
	}
	if strings.TrimSpace(values["project_id"]) == "" || strings.TrimSpace(values["task"]) == "" {
		return outcome{}, bad("project_id and task are required")
	}
	if len(values["idempotency_key"]) > 256 {
		return outcome{}, bad("idempotency_key exceeds 256 bytes")
	}
	return outcome{}, &apiError{http.StatusServiceUnavailable, "protected execution is unavailable"}
}
