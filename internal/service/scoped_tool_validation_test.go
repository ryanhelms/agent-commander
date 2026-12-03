package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestScopedToolRejectsAmbiguousNestedArgumentsBeforeApproval(t *testing.T) {
	var calls atomic.Int32
	tool := writeTool(&calls)
	tool.Descriptor.InputSchema = json.RawMessage(`{"type":"object"}`)
	f := newToolFixture(t, tool)
	grantWriteTool(t, f.dir)
	worker := f.run()
	for _, tc := range []struct {
		name string
		args string
	}{
		{"duplicate nested key", `{"text":{"x":1,"x":2}}`},
		{"escaped duplicate nested key", `{"text":{"x":1,"\u0078":2}}`},
		{"case-folded nested key", `{"text":[{"K":1,"K":2}]}`},
		{"invalid utf8", "{\"text\":\"" + string([]byte{0xff}) + "\"}"},
		{"unpaired surrogate", `{"text":"\ud800"}`},
		{"long number", `{"text":` + strings.Repeat("1", 129) + `}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			body := `{"id":"acme.test.note_create","version":1,"arguments":` + tc.args + `}`
			request := httptest.NewRequestWithContext(ctx, http.MethodPost, "/v1/runs/"+worker.RunID+"/workers/"+worker.ID+"/tools/calls", strings.NewReader(body))
			request.Header.Set("Authorization", "Bearer "+worker.Token)
			response := httptest.NewRecorder()
			f.api.ServeHTTP(response, request)
			if response.Code != http.StatusBadRequest {
				t.Fatalf("rejected input returned %d", response.Code)
			}
		})
	}
	var run Run
	if err := json.Unmarshal(f.call("GET", "/v1/runs/"+worker.RunID, "", nil, http.StatusOK, ""), &run); err != nil {
		t.Fatal(err)
	}
	if len(run.Requests) != 0 || calls.Load() != 0 {
		t.Fatalf("rejected inputs created %d requests and %d executions", len(run.Requests), calls.Load())
	}
	valid := `{"text":{"left":1.0,"right":[{"k":"é"}],"number":` + strings.Repeat("1", 128) + `}}`
	done := f.startToolCall(context.Background(), worker, valid)
	approval := f.pendingApproval(worker, "pending", nil)
	f.call("POST", "/v1/requests/"+approval.ID+"/reply", "", map[string]string{"answer": "allow"}, http.StatusOK, "")
	if result := receive(t, done); result.code != http.StatusOK || calls.Load() != 1 {
		t.Fatalf("valid call returned %d with %d executions", result.code, calls.Load())
	}
}
