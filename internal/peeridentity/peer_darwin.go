//go:build darwin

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
	var pid int
	var cred *unix.Xucred
	var readErr error
	if err = raw.Control(func(fd uintptr) {
		pid, readErr = unix.GetsockoptInt(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERPID)
		if readErr == nil {
			cred, readErr = unix.GetsockoptXucred(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERCRED)
		}
	}); err != nil {
		return Identity{}, err
	}
	if readErr != nil {
		return Identity{}, readErr
	}
	if pid <= 0 || cred == nil || cred.Version != 0 {
		return Identity{}, errors.New("invalid Unix peer credential")
	}
	return Identity{PID: pid, UID: cred.Uid}, nil
}
