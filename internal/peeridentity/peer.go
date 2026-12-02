// Package peeridentity reads kernel-reported credentials from a Unix socket.
// It is an observation, not an authentication or authorization decision.
package peeridentity

import (
	"errors"
	"net"
)

var ErrUnsupported = errors.New("Unix peer identity is unsupported on this platform")

// Identity describes the peer associated with the socket at connection time.
// PID reuse, inherited or passed sockets, process changes, and platform PID
// namespaces mean these values alone do not establish a trusted process.
type Identity struct {
	PID int
	UID uint32
}

// Read observes a connected Unix stream's peer. It must not be used as an
// authorization decision without independently binding the process identity,
// lifecycle and requested authority. No current production caller uses it.
func Read(conn *net.UnixConn) (Identity, error) {
	if conn == nil {
		return Identity{}, errors.New("nil Unix connection")
	}
	local, ok := conn.LocalAddr().(*net.UnixAddr)
	if !ok || local.Net != "unix" {
		return Identity{}, errors.New("expected a Unix stream connection")
	}
	return read(conn)
}
