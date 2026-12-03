package worktrees

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync/atomic"
	"time"
)

// BundleSource must return promptly from an in-progress ReadContext when ctx
// is canceled or its deadline expires. Implementations must not continue
// writing to p after returning and must return io.EOF itself at end of input.
// ReceiveStandalone calls ReadContext directly;
// it cannot enforce this contract for an uncooperative implementation.
type BundleSource interface {
	ReadContext(ctx context.Context, p []byte) (int, error)
}

type streamBundleSource struct {
	conn   net.Conn
	active atomic.Bool
}

// NewStreamBundleSource adapts a connected Go TCP or Unix stream. The caller
// retains responsibility for closing the connection and must give this source
// exclusive use of reads and read deadlines until receipt returns. Read
// deadlines are changed and reset; an earlier deadline is not preserved.
// Other connection types, including wrappers with unknown deadline behavior,
// are refused. Prompt cancellation depends on the underlying stream honoring
// its deadline; a failed deadline operation is reported and is not a guarantee
// that an already blocked read was interrupted. This does not authenticate the
// peer or authorize the bundle.
func NewStreamBundleSource(conn net.Conn) (BundleSource, error) {
	switch c := conn.(type) {
	case *net.TCPConn:
		if c == nil || c.RemoteAddr() == nil {
			return nil, errors.New("a connected TCP stream is required")
		}
	case *net.UnixConn:
		if c == nil || c.RemoteAddr() == nil || c.RemoteAddr().Network() != "unix" {
			return nil, errors.New("a connected Unix stream is required")
		}
	default:
		return nil, errors.New("unsupported bundle stream")
	}
	if err := conn.SetReadDeadline(time.Time{}); err != nil {
		return nil, fmt.Errorf("bundle stream deadlines unavailable: %w", err)
	}
	return &streamBundleSource{conn: conn}, nil
}

func (s *streamBundleSource) ReadContext(ctx context.Context, p []byte) (int, error) {
	if ctx == nil {
		return 0, errors.New("bundle read requires a context with a deadline")
	}
	if !s.active.CompareAndSwap(false, true) {
		return 0, errors.New("concurrent bundle reads are not supported")
	}
	defer s.active.Store(false)
	deadline, ok := ctx.Deadline()
	if !ok {
		return 0, errors.New("bundle read requires a deadline")
	}
	if err := bundleContextError(ctx); err != nil {
		return 0, err
	}
	if err := s.conn.SetReadDeadline(deadline); err != nil {
		return 0, fmt.Errorf("set bundle stream deadline: %w", err)
	}
	interrupted := make(chan error, 1)
	stop := context.AfterFunc(ctx, func() {
		interrupted <- s.conn.SetReadDeadline(time.Now())
	})
	n, readErr := s.conn.Read(p)
	var interruptErr error
	if !stop() {
		interruptErr = <-interrupted
	}
	resetErr := s.conn.SetReadDeadline(time.Time{})
	if err := bundleContextError(ctx); err != nil {
		return n, errors.Join(err, readErr, interruptErr, resetErr)
	}
	if interruptErr == nil && resetErr == nil {
		return n, readErr
	}
	return n, errors.Join(readErr, interruptErr, resetErr)
}

// Preserve both the standard cancellation sentinel and a more specific cause,
// such as revoked authority, without interpreting that cause as a policy check.
func bundleContextError(ctx context.Context) error {
	err := ctx.Err()
	if err == nil {
		return nil
	}
	cause := context.Cause(ctx)
	if cause == nil || errors.Is(err, cause) {
		return err
	}
	return errors.Join(err, cause)
}
