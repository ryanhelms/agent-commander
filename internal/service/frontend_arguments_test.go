package service

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// This always-on check exercises the service boundary and its live call queue.
// The separate socket integration checks the MCP and CLI adapters as well.
func TestFrontendArgumentsRejectedBeforeReservation(t *testing.T) {
	worker := &Worker{ID: "w", State: "working", Role: "worker", Control: &WorkerControl{
		Held: true, Generation: 1, Messages: []WorkerFollowUp{{ID: "turn", Status: "processing", Generation: 1}},
	}}
	s := newSectionTestService(nil, &Run{ID: "r", Status: "running", Workers: []*Worker{worker}})
	tools := []frontendTool{{Name: "select_document", Description: "Select", Parameters: []byte(`{"type":"object","properties":{"document":{"type":"integer"}},"required":["document"]}`)}}
	if err := compileFrontendTools(tools); err != nil {
		t.Fatal(err)
	}
	round := &frontendRound{operation: "turn", tools: tools}
	s.agentsState().frontendRounds = map[string][]*frontendRound{"w": {round}}
	invoke := func(actor, arguments string) (outcome, error) {
		t.Helper()
		body := []byte(`{"name":"select_document","arguments":` + arguments + `}`)
		r := httptest.NewRequest(http.MethodPost, "/v1/workers/w/frontend-tools/calls", nil)
		r.SetPathValue("worker", "w")
		r = r.WithContext(context.WithValue(r.Context(), bodyKey{}, body))
		return s.startFrontendCall(r, actor)
	}
	for _, args := range []string{
		`{"document":9007199254740993,"nested":{"key":"bad","key":"good"}}`,
		`{"document":9007199254740993,"nested":{"key":"bad","\u006bey":"good"}}`,
		`{"document":9007199254740993,"nested":[{"x":1,"x":2}]}`,
		`{"document":9007199254740993,"nested":{"K":1,"\u212a":2}}`,
		`{"document":9007199254740993,"nested":"\ud800"}`,
		`{"document":9007199254740993,"nested":0.` + strings.Repeat("1", 130) + `}`,
	} {
		_, err := invoke("w", args)
		var refusal *apiError
		if !errors.As(err, &refusal) || refusal.code != http.StatusBadRequest || len(round.calls) != 0 {
			t.Fatalf("arguments accepted or reserved: %s (%v, calls=%d)", args, err, len(round.calls))
		}
	}
	valid := `{ "document" : 9007199254740993, "label":"\u0041" }`
	if _, err := invoke("other", valid); err == nil || len(round.calls) != 0 {
		t.Fatalf("foreign worker reserved a call: %v", err)
	}
	if _, err := invoke("w", valid); err != nil || len(round.calls) != 1 || string(round.calls[0].Arguments) != valid {
		t.Fatalf("valid arguments changed or not reserved: %v, %+v", err, round.calls)
	}
}
