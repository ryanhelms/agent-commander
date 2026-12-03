package provider

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"sync"
	"time"
)

// This unwired experiment is not an authenticated bootstrap. A future caller
// must supply independently verified placement, peer identity and lease
// checks. UID, PID, a claimed worker ID and a socket pathname are not proof.
const runnerBootstrapLimit = 4 << 20
const runnerBootstrapAttempts = 8
const runnerBootstrapDuration = 15 * time.Second

var errRunnerBootstrapDenied = errors.New("runner bootstrap peer denied")

type runnerBootstrapOutcome uint8

const (
	runnerBootstrapNotSent runnerBootstrapOutcome = iota
	runnerBootstrapFrameWritten
	runnerBootstrapUncertain
)

// Callbacks are trusted, bounded and must honor context cancellation. Placement
// must establish a protected runtime endpoint outside checkouts and provide
// identity-safe cleanup; peer must bind this connection to the actual launch;
// lease must recheck the current reservation. No implementation is installed.
type runnerBootstrapChecks struct {
	placement func(context.Context, *net.UnixListener) error
	peer      func(context.Context, *net.UnixConn) error
	lease     func(context.Context) error
	cleanup   func() error
}

// serveRunnerBootstrap owns listener and calls cleanup on every return. The
// caller owns payload and must not mutate it during the initial copy. A
// completed frame does not prove consumption, and an
// attempted write is never replayable. Checks do not fence a subsequent
// revocation. The injected writer is only a fault-injection seam for tests.
func serveRunnerBootstrap(ctx context.Context, listener *net.UnixListener, payload []byte, checks runnerBootstrapChecks, write func(net.Conn, []byte) (int, error)) (outcome runnerBootstrapOutcome, err error) {
	if listener == nil {
		return runnerBootstrapNotSent, errors.New("runner bootstrap listener is required")
	}
	// Closing a UnixListener must never unlink a pathname that may have been
	// replaced. Cleanup belongs exclusively to the verified placement owner.
	listener.SetUnlinkOnClose(false)
	defer func() {
		_ = listener.Close()
		if checks.cleanup != nil {
			if cleanupErr := checks.cleanup(); cleanupErr != nil {
				if outcome == runnerBootstrapFrameWritten {
					outcome = runnerBootstrapUncertain
				}
				err = errors.Join(err, cleanupErr)
			}
		}
	}()
	if ctx == nil || checks.placement == nil || checks.peer == nil || checks.lease == nil || checks.cleanup == nil || len(payload) == 0 || len(payload) > runnerBootstrapLimit {
		return runnerBootstrapNotSent, errors.New("runner bootstrap configuration is unavailable or invalid")
	}
	payload = bytes.Clone(payload)
	defer clear(payload)
	ctx, cancel := context.WithTimeout(ctx, runnerBootstrapDuration)
	defer cancel()
	ctxError := func(err error) error { return errors.Join(err, ctx.Err(), context.Cause(ctx)) }
	if err := ctx.Err(); err != nil {
		return runnerBootstrapNotSent, ctxError(err)
	}
	if err := checks.placement(ctx, listener); err != nil {
		return runnerBootstrapNotSent, ctxError(err)
	}
	if err := checks.lease(ctx); err != nil {
		return runnerBootstrapNotSent, ctxError(err)
	}
	deadline, _ := ctx.Deadline()
	if err := listener.SetDeadline(deadline); err != nil {
		return runnerBootstrapNotSent, err
	}
	var activeMu sync.Mutex
	var active *net.UnixConn
	stop := context.AfterFunc(ctx, func() {
		_ = listener.Close()
		activeMu.Lock()
		if active != nil {
			_ = active.Close()
		}
		activeMu.Unlock()
	})
	defer stop()
	for attempts := 0; attempts < runnerBootstrapAttempts; attempts++ {
		conn, acceptErr := listener.AcceptUnix()
		if acceptErr != nil {
			if timed, ok := acceptErr.(net.Error); ok && timed.Timeout() && !time.Now().Before(deadline) {
				return runnerBootstrapNotSent, ctxError(errors.Join(acceptErr, context.DeadlineExceeded))
			}
			return runnerBootstrapNotSent, ctxError(acceptErr)
		}
		activeMu.Lock()
		active = conn
		activeMu.Unlock()
		if err := ctx.Err(); err != nil {
			_ = conn.Close()
			return runnerBootstrapNotSent, ctxError(err)
		}
		if err := conn.SetDeadline(deadline); err != nil {
			_ = conn.Close()
			return runnerBootstrapNotSent, err
		}
		verifyErr := checks.peer(ctx, conn)
		if verifyErr != nil {
			_ = conn.Close()
			activeMu.Lock()
			active = nil
			activeMu.Unlock()
			if verifyErr == errRunnerBootstrapDenied && ctx.Err() == nil {
				continue
			}
			return runnerBootstrapNotSent, ctxError(verifyErr)
		}
		defer conn.Close()
		if err := checks.placement(ctx, listener); err != nil {
			return runnerBootstrapNotSent, ctxError(err)
		}
		// A later connection cannot receive a second copy of the frame.
		if err := listener.Close(); err != nil {
			return runnerBootstrapNotSent, ctxError(err)
		}
		if err := checks.lease(ctx); err != nil {
			return runnerBootstrapNotSent, ctxError(err)
		}
		if err := ctx.Err(); err != nil {
			return runnerBootstrapNotSent, ctxError(err)
		}
		frame := make([]byte, 8+len(payload))
		defer clear(frame)
		copy(frame, "ACB1")
		binary.BigEndian.PutUint32(frame[4:8], uint32(len(payload)))
		copy(frame[8:], payload)
		if write == nil {
			write = func(conn net.Conn, data []byte) (int, error) { return conn.Write(data) }
		}
		// From this point delivery is ambiguous even when a write reports zero.
		outcome = runnerBootstrapUncertain
		for len(frame) != 0 {
			n, writeErr := write(conn, frame)
			if n < 0 || n > len(frame) {
				return outcome, errors.New("invalid runner bootstrap write result")
			}
			frame = frame[n:]
			if writeErr != nil {
				if timed, ok := writeErr.(net.Error); ok && timed.Timeout() && !time.Now().Before(deadline) {
					return outcome, ctxError(errors.Join(writeErr, context.DeadlineExceeded))
				}
				return outcome, ctxError(writeErr)
			}
			if n == 0 {
				return outcome, io.ErrShortWrite
			}
		}
		if err := ctx.Err(); err != nil {
			return outcome, ctxError(err)
		}
		return runnerBootstrapFrameWritten, nil
	}
	return runnerBootstrapNotSent, errRunnerBootstrapDenied
}
