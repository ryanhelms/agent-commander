//go:build !linux && !darwin

package peeridentity

import (
	"errors"
	"net"
	"path/filepath"
	"testing"
)

func TestUnsupported(t *testing.T) {
	path := filepath.Join(t.TempDir(), "socket")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Skipf("Unix stream sockets unavailable: %v", err)
	}
	defer listener.Close()
	conn, err := net.DialUnix("unix", nil, listener.Addr().(*net.UnixAddr))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := Read(conn); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("got %v; want unsupported", err)
	}
}
