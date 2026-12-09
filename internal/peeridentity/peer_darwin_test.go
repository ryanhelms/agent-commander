//go:build darwin

package peeridentity

import (
	"io"
	"net"
	"os"
	"os/exec"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestInheritedPeerChild(t *testing.T) {
	if os.Getenv("COMMANDER_TEST_INHERITED_PEER") != "1" {
		return
	}
	f := os.NewFile(3, "inherited-peer")
	if f == nil {
		t.Fatal("missing inherited socket")
	}
	defer f.Close()
	if _, err := f.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(f, make([]byte, 1)); err != nil {
		t.Fatal(err)
	}
}

func TestDarwinPeerPIDChangesWithInheritedSocket(t *testing.T) {
	fds, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	leftFile := os.NewFile(uintptr(fds[0]), "left")
	rightFile := os.NewFile(uintptr(fds[1]), "right")
	defer rightFile.Close()
	raw, err := net.FileConn(leftFile)
	_ = leftFile.Close()
	if err != nil {
		t.Fatal(err)
	}
	conn := raw.(*net.UnixConn)
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := rightFile.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(conn, make([]byte, 1)); err != nil {
		t.Fatal(err)
	}
	initial, err := Read(conn)
	if err != nil || initial.PID != os.Getpid() {
		t.Fatalf("initial peer %+v: %v", initial, err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestInheritedPeerChild$")
	cmd.Env = append(os.Environ(), "COMMANDER_TEST_INHERITED_PEER=1")
	cmd.ExtraFiles = []*os.File{rightFile}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	if _, err := io.ReadFull(conn, make([]byte, 1)); err != nil {
		t.Fatal(err)
	}
	current, err := Read(conn)
	if err != nil || current.PID != cmd.Process.Pid || current.UID != uint32(os.Geteuid()) {
		t.Fatalf("inherited peer %+v; want child PID %d: %v", current, cmd.Process.Pid, err)
	}
	if _, err := conn.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
}
