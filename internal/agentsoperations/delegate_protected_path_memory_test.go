//go:build commander_inmemory_test

package agentsoperations

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"agentcommander/internal/localapi"
)

func TestProtectedDelegateRejectsUntrustedRunPaths(t *testing.T) {
	var calls atomic.Int32
	var observed atomic.Value
	client := localapi.NewMemoryClientForTest(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		observed.Store(r.Method + " " + r.RequestURI)
		w.WriteHeader(http.StatusServiceUnavailable)
		fmt.Fprintln(w, `{"error":"protected execution is unavailable"}`)
	}), "worker-token")
	input := DelegateInput{Name: "reader", Task: "review"}
	for _, path := range []string{
		"/v1/runs/run/workers?", "/v1/runs/run?x=1", "/v1/runs/run#fragment", "/v1/runs/run/workers",
		"/v1/runs/%2F", "/v1/runs/a%2Fb", "/v1/runs/%3F", "/v1/runs/%23", "/v1/runs/%5C", "/v1/runs/%25", "/v1/runs/%FF",
		"/v1/runs/%2e%2e", "/v1/runs/%72un", "/v1/runs/", "/v1/projects/run", "/v1/runs/run%", "/v1/runs/" + string([]byte{0xff}),
	} {
		before := calls.Load()
		_, err := DelegateProtected(context.Background(), client, path, "parent", input)
		if err == nil || !strings.Contains(err.Error(), "no request sent") || calls.Load() != before {
			t.Fatalf("unsafe run path %q: error %v; calls %d->%d; last %v", path, err, before, calls.Load(), observed.Load())
		}
	}
	for _, run := range []string{"run", "run with space", "親", "�", "a+b", "colon:run", "a&b", "a=b", "mail@example"} {
		segment, err := localapi.Segment(run)
		if err != nil {
			t.Fatal(err)
		}
		path := "/v1/runs/" + segment
		before := calls.Load()
		_, err = DelegateProtected(context.Background(), client, path, "parent", input)
		want := "POST " + path + "/delegations-v2"
		if err == nil || calls.Load() != before+1 || observed.Load() != want {
			t.Fatalf("valid run %q: error %v; calls %d->%d; got %v want %s", run, err, before, calls.Load(), observed.Load(), want)
		}
	}
}
