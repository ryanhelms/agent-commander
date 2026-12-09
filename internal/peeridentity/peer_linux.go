//go:build linux

package peeridentity

import (
	"errors"
	"net"

	"golang.org/x/sys/unix"
)

func read(conn *net.UnixConn) (Identity, error) {
	raw, err := conn.SyscallConn()
	if err != nil {
		return Identity{}, err
	}
	var cred *unix.Ucred
	var readErr error
	if err = raw.Control(func(fd uintptr) {
		cred, readErr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
	}); err != nil {
		return Identity{}, err
	}
	if readErr != nil {
		return Identity{}, readErr
	}
	if cred == nil || cred.Pid <= 0 {
		return Identity{}, errors.New("invalid Unix peer credential")
	}
	return Identity{PID: int(cred.Pid), UID: cred.Uid}, nil
}
