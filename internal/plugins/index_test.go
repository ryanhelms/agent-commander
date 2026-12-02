package plugins

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestReadIndexFile(t *testing.T) {
	const empty = `{"schema":1,"plugins":[]}`
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	file := filepath.Join(dir, "plugin index #1.json")
	fifo := filepath.Join(dir, "plugin-index.fifo")
	if err := syscall.Mkfifo(fifo, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(empty), 0600); err != nil {
		t.Fatal(err)
	}
	fileURL := (&url.URL{Scheme: "file", Path: file}).String()
	for _, location := range []string{file, fileURL, "~/plugin index #1.json"} {
		index, err := ReadIndex(t.Context(), location)
		if err != nil || index.Schema != 1 || index.Plugins == nil || len(index.Plugins) != 0 {
			t.Errorf("ReadIndex(%q) = %+v, %v", location, index, err)
		}
	}
	for _, tc := range []struct{ location, problem string }{
		{dir, "regular file"},
		{fifo, "regular file"},
		{filepath.Join(dir, "missing.json"), "open plugin index file"},
		{"file://example.invalid/index.json", "local plugin index"},
		{"https://username:password@example.invalid/index.json", "without credentials"},
		{"https:example.invalid/index.json", "HTTPS URL"},
		{"http://example.invalid/index.json", "use HTTPS"},
		{"ftp://example.invalid/index.json", "use an HTTPS URL"},
	} {
		if _, err := ReadIndex(t.Context(), tc.location); err == nil || !strings.Contains(err.Error(), tc.problem) {
			t.Errorf("ReadIndex(%q) error = %v, want %q", tc.location, err, tc.problem)
		}
	}
	for _, tc := range []struct{ raw, problem string }{
		{`{"schema":1,`, "not JSON"},
		{empty + strings.Repeat(" ", MaxIndexBytes-len(empty)+1), "larger than 1048576 bytes"},
	} {
		if err := os.WriteFile(file, []byte(tc.raw), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := ReadIndex(t.Context(), file); err == nil || !strings.Contains(err.Error(), tc.problem) {
			t.Errorf("malformed file error = %v, want %q", err, tc.problem)
		}
	}
}

func TestReadIndexHTTPS(t *testing.T) {
	const indexJSON = `{"schema":1,"plugins":[{"id":"acme.demo","repository":"acme/demo","name":"Demo"}]}`
	mux := http.NewServeMux()
	mux.HandleFunc("/index", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.Header.Get("Accept") != "application/json" {
			t.Errorf("unexpected index request %s %v", r.Method, r.Header)
		}
		if r.Header.Get("Referer") != "" || r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" {
			t.Error("index request unexpectedly carries a referrer, cookie, or credential")
		}
		fmt.Fprint(w, indexJSON)
	})
	mux.HandleFunc("/redirect", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "fixture", Value: "key"})
		http.Redirect(w, r, "/index", http.StatusFound)
	})
	mux.HandleFunc("/downgrade", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://"+r.Host+"/index", http.StatusFound)
	})
	mux.HandleFunc("/credentials", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://username:password@"+r.Host+"/index", http.StatusFound)
	})
	mux.HandleFunc("/loop", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/loop", http.StatusFound)
	})
	mux.HandleFunc("/large", func(w http.ResponseWriter, _ *http.Request) {
		w.(http.Flusher).Flush()
		fmt.Fprint(w, indexJSON, strings.Repeat(" ", MaxIndexBytes))
	})
	server := httptest.NewTLSServer(mux)
	t.Cleanup(server.Close)
	client := indexHTTPClient()
	client.Transport = server.Client().Transport
	for _, path := range []string{"/index", "/redirect?fixture=query"} {
		target, err := url.Parse(server.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		index, err := readIndexWeb(t.Context(), client, target)
		if err != nil || len(index.Plugins) != 1 || index.Plugins[0].ID != "acme.demo" {
			t.Errorf("readIndexWeb(%s) = %+v, %v", path, index, err)
		}
	}
	for _, tc := range []struct{ path, problem string }{
		{"/downgrade", "redirects require HTTPS"},
		{"/credentials", "redirects require HTTPS"},
		{"/loop", "too many plugin index redirects"},
		{"/large", "larger than 1048576 bytes"},
		{"/missing", "HTTP 404"},
	} {
		target, err := url.Parse(server.URL + tc.path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := readIndexWeb(t.Context(), client, target); err == nil || !strings.Contains(err.Error(), tc.problem) {
			t.Errorf("readIndexWeb(%s) error = %v, want %q", tc.path, err, tc.problem)
		}
	}
}
