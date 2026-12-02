//go:build !linux && !darwin

package peeridentity

import "net"

func read(*net.UnixConn) (Identity, error) { return Identity{}, ErrUnsupported }
