package provider

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Transport-only gateways exist for legacy fixtures. Production callers must
// use the constructor that requires an admission evaluator.
func newFixtureStdioWorkerGateway(ownerSocket, workerToken string) (*StdioWorkerGateway, error) {
	return newStdioWorkerGateway(ownerSocket, workerToken, nil)
}

func TestStdioWorkerGatewayRejectsWrongCertificate(t *testing.T) {
	server, err := newFixtureStdioWorkerGateway("/missing-owner-socket", "worker-token")
	if err != nil {
		t.Fatal(err)
	}
	wrong, err := newFixtureStdioWorkerGateway("/missing-owner-socket", "worker-token")
	if err != nil {
		t.Fatal(err)
	}
	defer wrong.Close()
	dir, err := os.MkdirTemp("/tmp", "ac-gateway-pipe-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	listener, err := net.Listen("unix", filepath.Join(dir, "pipe.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	guest, err := net.Dial("unix", filepath.Join(dir, "pipe.sock"))
	if err != nil {
		t.Fatal(err)
	}
	host, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- server.Serve(ctx, host) }()
	if _, _, err := connectStdioWorkerGateway(ctx, wrong.Certificate(), guest); err == nil {
		t.Fatal("gateway accepted a different certificate")
	}
	_ = guest.Close()
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal("gateway did not stop after the peer disconnected")
	}
}

func TestStdioWorkerGatewayRequiresPrivateDirectory(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	host, guest := net.Pipe()
	defer host.Close()
	if err := RunStdioWorkerGateway(context.Background(), filepath.Join(dir, "gateway.sock"), "", guest); err == nil {
		t.Fatal("gateway accepted a publicly accessible socket directory")
	}
}
