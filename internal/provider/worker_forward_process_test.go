package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"agentcommander/internal/service"
)

type forwardProcessLauncher struct{ started chan service.LaunchSpec }

func (l forwardProcessLauncher) Launch(_ context.Context, spec service.LaunchSpec) error {
	l.started <- spec
	return nil
}

func (forwardProcessLauncher) Stop(context.Context, string) error { return nil }

func forwardSocketClient(socket string) *http.Client {
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}
	return &http.Client{Transport: transport, Timeout: 5 * time.Second}
}

// This test exercises the real service and forward across a process boundary.
// It does not establish filesystem or owner-socket isolation for the worker.
func TestWorkerForwardAgainstServiceFromProcess(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "ac-gateway-service-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	ownerSocket := filepath.Join(dir, "owner.sock")
	listener, err := net.Listen("unix", ownerSocket)
	if err != nil {
		t.Fatal(err)
	}
	launcher := forwardProcessLauncher{started: make(chan service.LaunchSpec, 2)}
	handler, err := service.New(dir, launcher)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })
	owner := forwardSocketClient(ownerSocket)
	createRun := func() service.LaunchSpec {
		t.Helper()
		body, err := json.Marshal(map[string]string{"path": dir, "task": "Exercise worker gateway"})
		if err != nil {
			t.Fatal(err)
		}
		response, err := owner.Post("http://commander/v1/runs", "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		if response.StatusCode != http.StatusCreated {
			data, _ := io.ReadAll(response.Body)
			t.Fatalf("create run: status %d: %s", response.StatusCode, data)
		}
		select {
		case spec := <-launcher.started:
			return spec
		case <-time.After(5 * time.Second):
			t.Fatal("worker did not start")
			return service.LaunchSpec{}
		}
	}
	worker := createRun()
	other := createRun()
	forward, closeForward, err := startWorkerForward(ownerSocket, worker.Token)
	if err != nil {
		t.Fatal(err)
	}
	defer closeForward()
	child := exec.Command(os.Args[0], "-test.run=^TestWorkerForwardProcessClient$")
	child.Env = append(os.Environ(),
		"AC_FORWARD_PROCESS_SOCKET="+forward,
		"AC_FORWARD_PROCESS_WORKER="+worker.Token,
		"AC_FORWARD_PROCESS_OTHER="+other.Token,
		"AC_FORWARD_PROCESS_RUN="+worker.RunID,
	)
	if output, err := child.CombinedOutput(); err != nil {
		t.Fatalf("worker process failed: %v\n%s", err, output)
	}
}

func TestWorkerForwardProcessClient(t *testing.T) {
	socket := os.Getenv("AC_FORWARD_PROCESS_SOCKET")
	if socket == "" {
		return
	}
	client := forwardSocketClient(socket)
	for _, test := range []struct {
		name, token, path string
		status            int
	}{
		{"missing credential", "", "/v1/projects", http.StatusUnauthorized},
		{"other worker credential", os.Getenv("AC_FORWARD_PROCESS_OTHER"), "/v1/projects", http.StatusUnauthorized},
		{"owner route", os.Getenv("AC_FORWARD_PROCESS_WORKER"), "/v1/projects", http.StatusForbidden},
		{"worker run", os.Getenv("AC_FORWARD_PROCESS_WORKER"), "/v1/runs/" + os.Getenv("AC_FORWARD_PROCESS_RUN"), http.StatusOK},
	} {
		t.Run(test.name, func(t *testing.T) {
			request, err := http.NewRequest("GET", "http://commander"+test.path, nil)
			if err != nil {
				t.Fatal(err)
			}
			if test.token != "" {
				request.Header.Set("Authorization", "Bearer "+test.token)
			}
			response, err := client.Do(request)
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			if response.StatusCode != test.status {
				data, _ := io.ReadAll(response.Body)
				t.Fatalf("got HTTP %d, want %d: %s", response.StatusCode, test.status, data)
			}
		})
	}
}
