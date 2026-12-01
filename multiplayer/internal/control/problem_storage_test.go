package control

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestProblemNamesExhaustedStorage(t *testing.T) {
	for _, tc := range []struct {
		code   string
		status int
		msg    string
	}{
		{"53100", http.StatusInsufficientStorage, "relay storage full"},
		{"53300", http.StatusInsufficientStorage, "relay storage full"},
		{"23505", http.StatusConflict, "operation conflicts with existing state"},
		{"57P01", http.StatusServiceUnavailable, "control store unavailable"},
	} {
		w := httptest.NewRecorder()
		problem(w, fmt.Errorf("write: %w", &pgconn.PgError{Code: tc.code}))
		var body map[string]string
		if err := json.NewDecoder(w.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if w.Code != tc.status || body["error"] != tc.msg {
			t.Fatalf("%s: got %d %q, want %d %q", tc.code, w.Code, body["error"], tc.status, tc.msg)
		}
	}
}
