package service

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// These malformed requests must be refused before the handler consults any
// service state. This fixture creates no service, files, or network listener.
func TestScopedToolAmbiguousEnvelopeRejectedInMemory(t *testing.T) {
	for _, body := range []string{
		`{"id":"acme.test.echo","ID":"acme.test.echo","version":1,"arguments":{}}`,
		`{"id":"acme.test.echo","\u0069d":"acme.test.echo","version":1,"arguments":{}}`,
		`{"id":"acme.test.echo","version":1,"arguments":{"value":"\ud800"}}`,
		`{"id":"acme.test.echo","version":1,"arguments":{"n":` + strings.Repeat("1", 129) + `}}`,
		"{\"id\":\"acme.test.echo\",\"version\":1,\"arguments\":{\"value\":\"" + string([]byte{0xff}) + "\"}}",
	} {
		request := httptest.NewRequest(http.MethodPost, "/v1/runs/r/workers/w/tools/calls", strings.NewReader(body))
		response := httptest.NewRecorder()
		(&service{}).callScopedTool(response, request)
		if response.Code != http.StatusBadRequest {
			t.Fatalf("ambiguous envelope returned status %d", response.Code)
		}
	}
}
