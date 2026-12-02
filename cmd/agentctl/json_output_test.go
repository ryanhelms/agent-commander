package main

import (
	"bytes"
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

func TestJSONOutputChild(t *testing.T) {
	if os.Getenv("AC_TEST_JSON_OUTPUT_CHILD") != "1" {
		t.Skip("subprocess helper")
	}
	var args []string
	if err := json.Unmarshal([]byte(os.Getenv("AC_TEST_JSON_OUTPUT_ARGS")), &args); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := run(args); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

func TestCommandOutputPreservesJSONNumbers(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "ac-json-output-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "service.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	const response = `{"id":"r","large":9007199254740993,"negative":-9007199254740993,"decimal":1.234567890123456789,"text":"<tag>"}`
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer test-token" {
			http.Error(w, "unauthorized", http.StatusForbidden)
			return
		}
		switch r.URL.Path {
		case "/v1/test", "/v1/runs/r":
			_, _ = w.Write([]byte(response + " \n"))
		case "/v1/exponent":
			_, _ = w.Write([]byte(`{"exponent":1e1000}`))
		case "/v1/unicode":
			_, _ = w.Write([]byte("{\"bad\":\"\xff\",\"dup\":1,\"dup\":2}"))
		case "/v1/invalid":
			_, _ = w.Write([]byte(`{"broken":`))
		default:
			http.Error(w, `{"error":"denied"}`, http.StatusForbidden)
		}
	})}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	command := func(args ...string) (string, string, error) {
		t.Helper()
		encoded, _ := json.Marshal(args)
		cmd := exec.CommandContext(t.Context(), exe, "-test.run=^TestJSONOutputChild$")
		cmd.Env = append(os.Environ(), "AC_TEST_JSON_OUTPUT_CHILD=1", "AC_TEST_JSON_OUTPUT_ARGS="+string(encoded),
			"AGENT_COMMANDER_HOME="+dir, "AGENT_COMMANDER_SOCKET="+socket, "AGENT_COMMANDER_TOKEN=test-token")
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		return stdout.String(), stderr.String(), err
	}
	for _, args := range [][]string{{"api", "GET", "/v1/test"}, {"show", "r"}} {
		out, stderr, err := command(args...)
		if err != nil || stderr != "" || !json.Valid([]byte(out)) || !strings.HasSuffix(out, "\n") || strings.HasSuffix(out, "\n\n") {
			t.Fatalf("%v: output %q, stderr %q, error %v", args, out, stderr, err)
		}
		for _, literal := range []string{"9007199254740993", "-9007199254740993", "1.234567890123456789", `\u003ctag\u003e`} {
			if !strings.Contains(out, literal) {
				t.Errorf("%v lost JSON literal %q: %s", args, literal, out)
			}
		}
	}
	if out, stderr, err := command("api", "GET", "/v1/exponent"); err != nil || stderr != "" || !strings.Contains(out, "1e1000") {
		t.Errorf("large exponent: output %q, stderr %q, error %v", out, stderr, err)
	}
	if out, stderr, err := command("api", "GET", "/v1/unicode"); err != nil || stderr != "" {
		t.Errorf("unicode normalization: output %q, stderr %q, error %v", out, stderr, err)
	} else {
		var value struct {
			Bad string `json:"bad"`
			Dup int    `json:"dup"`
		}
		if err := json.Unmarshal([]byte(out), &value); err != nil || value.Bad != "\ufffd" || value.Dup != 2 {
			t.Errorf("existing JSON decoding behavior changed: %q (%v)", out, err)
		}
	}
	for _, tc := range []struct{ path, want string }{{"/v1/invalid", "invalid JSON"}, {"/v1/denied", "denied"}} {
		out, stderr, err := command("api", "GET", tc.path)
		if err == nil || out != "" || !strings.Contains(stderr, tc.want) {
			t.Errorf("%s: output %q, stderr %q, error %v", tc.path, out, stderr, err)
		}
	}
}
