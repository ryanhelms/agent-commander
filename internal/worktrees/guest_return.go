package worktrees

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"time"
)

// BundleSink writes to a transport which must promptly interrupt an active
// WriteContext when its context is canceled or expires. It must not retain p
// or continue writing after returning. ProduceStandalone cannot enforce this
// for an uncooperative implementation. The caller owns framing, EOF, transport
// identity, and closing the sink; a successful write does not prove receipt.
type BundleSink interface {
	WriteContext(context.Context, []byte) (int, error)
}

// ProduceStandalone produces an untrusted worker return bundle. It MUST run
// inside the independently isolated guest, never on the host against a
// guest-writable Git directory: repository configuration may execute code.
// The future caller must verify the launch, assignment and transport, enforce
// CPU, disk and process quotas, provide private guest scratch and prevent
// concurrent mutation of the checkout and scratch throughout this operation.
// The recorded branch/base and returned revision are observations, not grants;
// the host must reauthorize and independently verify the received bundle.
// A failure after writing starts is an uncertain delivery, not a rollback.
// The sink remains caller-owned and must satisfy BundleSink's cancellation
// contract. No credentials are accepted by this operation.
func ProduceStandalone(ctx context.Context, assignment Checkout, scratchParent string, sink BundleSink) (revision string, err error) {
	return produceStandalone(ctx, assignment, scratchParent, sink, maxStandaloneBundleBytes)
}

func produceStandalone(ctx context.Context, assignment Checkout, scratchParent string, sink BundleSink, limit int64) (revision string, resultErr error) {
	if ctx == nil {
		return "", errors.New("guest bundle requires a deadline")
	}
	defer func() { resultErr = errors.Join(resultErr, bundleContextError(ctx)) }()
	if _, ok := ctx.Deadline(); !ok || limit <= 0 || limit > maxStandaloneBundleBytes || nilBundleSink(sink) {
		return "", errors.New("guest bundle requires a deadline, bounded sink and size")
	}
	if err := bundleContextError(ctx); err != nil {
		return "", err
	}
	worker, ok := strings.CutPrefix(assignment.Branch, "commander/")
	if !ok || !idPattern.MatchString(worker) || !objectIDPattern.MatchString(assignment.Base) || !filepath.IsAbs(assignment.Path) || !filepath.IsAbs(scratchParent) {
		return "", errors.New("recorded guest checkout, branch, base and scratch are required")
	}
	checkout, err := filepath.EvalSymlinks(assignment.Path)
	if err != nil {
		return "", err
	}
	scratch, err := filepath.EvalSymlinks(scratchParent)
	if err != nil {
		return "", err
	}
	run := func(args ...string) (string, error) { return isolatedGit(ctx, checkout, nil, nil, args...) }
	root, err := run("rev-parse", "--show-toplevel")
	if err != nil {
		return "", err
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil || root != checkout || withinDirectory(root, scratch) {
		return "", errors.New("guest scratch must be outside the assigned checkout")
	}
	common, err := run("rev-parse", "--git-common-dir")
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(common) {
		common = filepath.Join(checkout, common)
	}
	common, err = filepath.EvalSymlinks(common)
	if err != nil || withinDirectory(common, scratch) {
		return "", errors.New("guest scratch must be outside the assigned Git directory")
	}
	branch, err := run("symbolic-ref", "--quiet", "HEAD")
	if err != nil || branch != "refs/heads/"+assignment.Branch {
		return "", errors.New("guest checkout is not on the assigned branch")
	}
	head, err := run("rev-parse", "--verify", "--end-of-options", "HEAD^{commit}")
	if err != nil || !objectIDPattern.MatchString(head) || len(head) != len(assignment.Base) {
		return "", errors.New("guest revision is unavailable or has the wrong object format")
	}
	base, err := run("rev-parse", "--verify", "--end-of-options", assignment.Base+"^{commit}")
	if err != nil || base != assignment.Base {
		return "", errors.New("guest assignment base is unavailable")
	}
	if _, err := run("merge-base", "--is-ancestor", base, head); err != nil {
		return "", errors.New("guest revision does not descend from its recorded base")
	}
	dir, err := os.MkdirTemp(scratch, ".commander-guest-return-")
	if err != nil {
		return "", err
	}
	defer func() {
		if err := os.RemoveAll(dir); err != nil {
			resultErr = errors.Join(resultErr, fmt.Errorf("remove guest bundle scratch: %w", err))
		}
	}()
	path := filepath.Join(dir, "return.bundle")
	if _, err := run("bundle", "create", path, "refs/heads/"+assignment.Branch); err != nil {
		return "", fmt.Errorf("create guest bundle: %w", err)
	}
	heads, err := run("bundle", "list-heads", path)
	fields := strings.Fields(heads)
	if err != nil || len(fields) != 2 || fields[0] != head || fields[1] != branch {
		return "", errors.New("guest bundle has an unexpected branch or revision")
	}
	current, err := run("rev-parse", "--verify", "--end-of-options", "HEAD^{commit}")
	if err != nil || current != head {
		return "", errors.New("guest revision changed while bundling")
	}
	currentBranch, err := run("symbolic-ref", "--quiet", "HEAD")
	if err != nil || currentBranch != branch {
		return "", errors.New("guest branch changed while bundling")
	}
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > limit {
		return "", errors.New("guest bundle is unavailable or exceeds the size limit")
	}
	// Read one byte past the cap so a concurrent file growth is never sent
	// beyond it. The caller must still exclude concurrent guest mutation.
	reader := io.LimitReader(file, limit+1)
	buf := make([]byte, 32<<10)
	var written int64
	for {
		if err := bundleContextError(ctx); err != nil {
			return "", err
		}
		n, readErr := reader.Read(buf)
		if written+int64(n) > limit {
			return "", errors.New("guest bundle exceeds the size limit")
		}
		for offset := 0; offset < n; {
			count, writeErr := sink.WriteContext(ctx, buf[offset:n])
			if count < 0 || count > n-offset {
				return "", errors.New("invalid guest bundle write count")
			}
			offset += count
			written += int64(count)
			if writeErr != nil {
				return "", writeErr
			}
			if count == 0 {
				return "", io.ErrNoProgress
			}
			if err := bundleContextError(ctx); err != nil {
				return "", err
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return "", readErr
		}
		if n == 0 {
			return "", io.ErrNoProgress
		}
	}
	if written != info.Size() {
		return "", errors.New("guest bundle changed while sending")
	}
	return head, nil
}

func nilBundleSink(sink BundleSink) bool {
	if sink == nil {
		return true
	}
	// Interface implementations may be nil pointers or other nilable values.
	value := reflect.ValueOf(sink)
	switch value.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return value.IsNil()
	default:
		return false
	}
}

type streamBundleSink struct {
	conn   net.Conn
	active atomic.Bool
}

// NewStreamBundleSink supports connected TCP and Unix streams. The caller must
// provide exclusive write/deadline ownership until the producer returns and
// separately signal end of bundle. A deadline failure is reported but cannot
// guarantee interruption of an already blocked write. It does not authenticate
// the peer or authorize transfer.
func NewStreamBundleSink(conn net.Conn) (BundleSink, error) {
	switch c := conn.(type) {
	case *net.TCPConn:
		if c == nil || c.RemoteAddr() == nil {
			return nil, errors.New("connected TCP stream required")
		}
	case *net.UnixConn:
		if c == nil || c.RemoteAddr() == nil || c.RemoteAddr().Network() != "unix" {
			return nil, errors.New("connected Unix stream required")
		}
	default:
		return nil, errors.New("unsupported guest bundle stream")
	}
	if err := conn.SetWriteDeadline(time.Time{}); err != nil {
		return nil, fmt.Errorf("guest bundle deadlines unavailable: %w", err)
	}
	return &streamBundleSink{conn: conn}, nil
}

func (s *streamBundleSink) WriteContext(ctx context.Context, p []byte) (int, error) {
	if ctx == nil {
		return 0, errors.New("guest bundle write requires a deadline")
	}
	if !s.active.CompareAndSwap(false, true) {
		return 0, errors.New("concurrent guest bundle writes are unsupported")
	}
	defer s.active.Store(false)
	deadline, ok := ctx.Deadline()
	if !ok {
		return 0, errors.New("guest bundle write requires a deadline")
	}
	if err := bundleContextError(ctx); err != nil {
		return 0, err
	}
	if err := s.conn.SetWriteDeadline(deadline); err != nil {
		return 0, err
	}
	interrupted := make(chan error, 1)
	stop := context.AfterFunc(ctx, func() { interrupted <- s.conn.SetWriteDeadline(time.Now()) })
	n, writeErr := s.conn.Write(p)
	var interruptErr error
	if !stop() {
		interruptErr = <-interrupted
	}
	resetErr := s.conn.SetWriteDeadline(time.Time{})
	return n, errors.Join(writeErr, interruptErr, resetErr, bundleContextError(ctx))
}
