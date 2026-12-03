package main

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestProtectedDelegateUnicodeSubprocess(t *testing.T) {
	which := os.Getenv("AC_PROTECTED_TEST_FIELD")
	if which == "" {
		t.Skip("protected CLI subprocess")
	}
	value := os.Getenv("AC_PROTECTED_TEST_VALUE")
	args := []string{"delegate-protected", "--client", "client", "--host", "host", "--kind", "review", "--idempotency-key", "key", "run", "parent", "name", "task"}
	indices := map[string]int{"client": 2, "host": 4, "kind": 6, "key": 8, "run": 9, "parent": 10, "name": 11, "task": 12}
	args[indices[which]] = value
	if err := run(args); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

func TestProtectedDelegateUnicodeCLI(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "ac-protected-unicode-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "s.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	requests := make(chan map[string]string, 2)
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		requests <- body
		w.WriteHeader(http.StatusServiceUnavailable)
		fmt.Fprint(w, `{"error":"unavailable"}`)
	})}
	go server.Serve(listener)
	t.Cleanup(func() { _ = server.Close() })
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	invoke := func(field, value string) string {
		cmd := exec.CommandContext(t.Context(), exe, "-test.run=^TestProtectedDelegateUnicodeSubprocess$")
		cmd.Env = append(os.Environ(), "AC_PROTECTED_TEST_FIELD="+field, "AC_PROTECTED_TEST_VALUE="+value, "AGENT_COMMANDER_HOME="+dir, "AGENT_COMMANDER_SOCKET="+socket)
		out, err := cmd.CombinedOutput()
		if err == nil {
			t.Fatalf("%s unexpectedly succeeded: %s", field, out)
		}
		return string(out)
	}
	for _, field := range []string{"run", "parent", "name", "task", "client", "host", "kind", "key"} {
		if out := invoke(field, string([]byte{0xff})); !strings.Contains(out, "valid UTF-8") {
			t.Fatalf("%s: %s", field, out)
		}
	}
	for _, tc := range []struct{ field, value, message string }{
		{"name", "\u00a0", "name and task"},
		{"task", "\u00a0", "name and task"},
		{"key", strings.Repeat("é", 129), "256 bytes"},
		{"run", "/", "identifier"},
	} {
		if out := invoke(tc.field, tc.value); !strings.Contains(out, tc.message) {
			t.Fatalf("schema-valid %s: %s", tc.field, out)
		}
	}
	select {
	case body := <-requests:
		t.Fatalf("invalid UTF-8 dispatched: %v", body)
	default:
	}
	if out := invoke("name", "�"); !strings.Contains(out, "503") {
		t.Fatalf("valid U+FFFD not dispatched: %s", out)
	}
	if body := <-requests; body["name"] != "�" {
		t.Fatalf("U+FFFD changed: %v", body)
	}
}
