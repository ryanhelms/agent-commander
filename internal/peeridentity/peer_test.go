//go:build darwin || linux

package peeridentity

import (
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// This process connects itself; the parent compares the kernel result to the
// PID returned by exec rather than trusting data supplied by the connection.
func TestPeerSubprocess(t *testing.T) {
	path := os.Getenv("COMMANDER_TEST_PEER_SOCKET")
	if path == "" {
		return
	}
	conn, err := net.DialTimeout("unix", path, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(conn, make([]byte, 1)); err != nil {
		t.Fatal(err)
	}
}

func TestRejectUnconnectedAndPacketSockets(t *testing.T) {
	if _, err := Read(&net.UnixConn{}); err == nil {
		t.Fatal("uninitialized connection accepted")
	}
	fd, err := unix.Socket(unix.AF_UNIX, unix.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	file := os.NewFile(uintptr(fd), "unconnected")
	conn, err := net.FileConn(file)
	_ = file.Close()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := Read(conn.(*net.UnixConn)); err == nil {
		t.Fatal("unconnected socket accepted")
	}

	dir, err := os.MkdirTemp("/tmp", "ac-peer-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	addr := &net.UnixAddr{Name: filepath.Join(dir, "datagram"), Net: "unixgram"}
	packet, err := net.ListenUnixgram("unixgram", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer packet.Close()
	if _, err := Read(packet); err == nil {
		t.Fatal("Unix datagram accepted")
	}
	listener, err := net.ListenUnix("unixpacket", &net.UnixAddr{Name: filepath.Join(dir, "packet"), Net: "unixpacket"})
	if err != nil {
		t.Logf("Unix packet sockets unavailable: %v", err)
		return
	}
	defer listener.Close()
	packetConn, err := net.DialUnix("unixpacket", nil, listener.Addr().(*net.UnixAddr))
	if err != nil {
		t.Fatal(err)
	}
	defer packetConn.Close()
	if _, err := Read(packetConn); err == nil {
		t.Fatal("Unix packet socket accepted")
	}
}

func TestReadUnixPeer(t *testing.T) {
	if _, err := Read(nil); err == nil {
		t.Fatal("nil connection accepted")
	}
	// Keep the path short enough for Darwin's Unix socket path limit.
	dir, err := os.MkdirTemp("", "ac-peer-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	path := filepath.Join(dir, "socket")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	if err := listener.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestPeerSubprocess$")
	cmd.Env = append(os.Environ(), "COMMANDER_TEST_PEER_SOCKET="+path)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	conn, err := listener.AcceptUnix()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(conn, make([]byte, 1)); err != nil {
		t.Fatal(err)
	}
	got, err := Read(conn)
	if err != nil {
		t.Fatal(err)
	}
	if got.PID != cmd.Process.Pid || got.UID != uint32(os.Geteuid()) {
		t.Fatalf("got peer %+v; want PID %d UID %d", got, cmd.Process.Pid, os.Geteuid())
	}
	if _, err := conn.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(conn); err == nil {
		t.Fatal("closed connection accepted")
	}
}
