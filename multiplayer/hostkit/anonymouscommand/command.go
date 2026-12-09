// Package anonymouscommand passes bounded configuration to a child through an
// inherited anonymous descriptor. It does not authenticate or isolate the child.
package anonymouscommand

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"runtime"
	"sync"
	"time"
)

// Command owns the descriptor and its delivery goroutine. The child receives
// the read end as descriptor 3. Call Close even if Start is never called.
// Neither successful delivery nor child exit proves the child consumed data.
type Command struct {
	cmd       *exec.Cmd
	mu        sync.Mutex
	reader    *os.File
	writer    *os.File
	data      []byte
	input     []byte
	delivery  chan error
	started   bool
	launched  bool
	waiting   bool
	interrupt bool
	closed    bool
	once      sync.Once
	closeErr  error
}

// New creates a command with one anonymous configuration descriptor. The
// caller supplies an operation-specific maximum; data is never put in argv.
// Descriptor delivery is supported only on macOS and Linux.
func New(ctx context.Context, executable string, data []byte, maxBytes int, args ...string) (*Command, error) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		return nil, errors.New("anonymous configuration is unsupported on this platform")
	}
	if ctx == nil || len(data) == 0 || maxBytes <= 0 || len(data) > maxBytes {
		return nil, errors.New("anonymous configuration is invalid or exceeds its limit")
	}
	reader, writer, err := os.Pipe()
	if err != nil {
		return nil, errors.New("cannot create anonymous configuration")
	}
	// Go raises SIGPIPE on a broken write through an os.File created as fd 1
	// or 2. Closed standard descriptors can be reused by Pipe, so refuse that
	// case without changing the process-wide signal disposition.
	raw, err := writer.SyscallConn()
	unsafeWriter := true
	if err == nil {
		err = raw.Control(func(fd uintptr) { unsafeWriter = fd == 1 || fd == 2 })
	}
	if err != nil || unsafeWriter {
		_ = reader.Close()
		_ = writer.Close()
		return nil, errors.New("cannot create anonymous configuration")
	}
	cmd := exec.CommandContext(ctx, executable, args...)
	cmd.ExtraFiles = []*os.File{reader}
	return &Command{cmd: cmd, reader: reader, writer: writer, data: append([]byte(nil), data...)}, nil
}

// SetEnv configures the child environment before Start. It must not contain
// the anonymous data. The input slice is copied.
func (p *Command) SetEnv(env []string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.started || p.closed {
		return errors.New("anonymous command is closed or started")
	}
	p.cmd.Env = append([]string{}, env...)
	return nil
}

func (p *Command) SetDirectory(dir string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.started || p.closed {
		return errors.New("anonymous command is closed or started")
	}
	p.cmd.Dir = dir
	return nil
}

// SetInputBytes supplies in-memory stdin. It does not accept an arbitrary
// blocking reader. The caller remains responsible for its copy and size.
// Wait clears the internal copy after the child and stdin delivery end; a
// started command must therefore always be waited on, even after Close.
func (p *Command) SetInputBytes(input []byte) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.started || p.closed {
		return errors.New("anonymous command is closed or started")
	}
	clear(p.input)
	p.input = append([]byte(nil), input...)
	p.cmd.Stdin = bytes.NewReader(p.input)
	return nil
}

// SetArguments replaces argv before Start without changing the executable.
// Callers must not put the anonymous configuration in arguments.
func (p *Command) SetArguments(args []string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.started || p.closed || len(args) == 0 {
		return errors.New("anonymous command arguments are invalid or unavailable")
	}
	p.cmd.Args = append([]string(nil), args...)
	return nil
}

// InterruptOnCancel sends an interrupt to the direct child when its context
// is canceled. It does not provide a descendant-process boundary.
func (p *Command) InterruptOnCancel() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.started || p.closed {
		return errors.New("anonymous command cancellation is unavailable")
	}
	p.cmd.Cancel = func() error { return p.cmd.Process.Signal(os.Interrupt) }
	p.interrupt = true
	return nil
}

// SetOutput configures child output before Start. Callers must handle output
// and descendant lifetime according to their operation's sensitivity.
func (p *Command) SetOutput(stdout, stderr io.Writer) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.started || p.closed || p.cmd.Stdout != nil || p.cmd.Stderr != nil {
		return errors.New("anonymous command output is unavailable or already set")
	}
	p.cmd.Stdout, p.cmd.Stderr = stdout, stderr
	return nil
}

func (p *Command) SetWaitDelay(delay time.Duration) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.started || p.closed || delay < 0 {
		return errors.New("anonymous command wait delay is invalid or unavailable")
	}
	p.cmd.WaitDelay = delay
	return nil
}

// Arguments returns a copy of argv for diagnostics or validation.
func (p *Command) Arguments() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.cmd.Args...)
}

// Kill signals the direct child. It does not terminate descendants.
func (p *Command) Kill() error {
	p.mu.Lock()
	process := p.cmd.Process
	p.mu.Unlock()
	if process == nil {
		return errors.New("anonymous command has not started")
	}
	return process.Kill()
}

// Start begins delivery only after the child starts, avoiding a blocked write
// before a reader exists.
func (p *Command) Start() error {
	p.mu.Lock()
	if p.closed || p.started {
		p.mu.Unlock()
		return errors.New("anonymous command is closed or started")
	}
	if p.interrupt && p.cmd.WaitDelay <= 0 {
		p.mu.Unlock()
		return errors.New("interrupt cancellation requires a positive wait delay")
	}
	p.started = true
	if err := p.cmd.Start(); err != nil {
		p.mu.Unlock()
		_ = p.Close()
		return err
	}
	p.launched = true
	_ = p.reader.Close()
	p.delivery = make(chan error, 1)
	go func(data []byte, done chan<- error) {
		n, err := p.writer.Write(data)
		if err == nil && n != len(data) {
			err = io.ErrShortWrite
		}
		_ = p.writer.Close()
		done <- err
	}(p.data, p.delivery)
	p.mu.Unlock()
	return nil
}

// Close interrupts a blocked delivery and waits for it to end. Returned
// errors do not contain the configuration data.
func (p *Command) Close() error {
	p.once.Do(func() {
		p.mu.Lock()
		p.closed = true
		_ = p.reader.Close()
		_ = p.writer.Close()
		if !p.launched {
			clear(p.input)
			p.input = nil
			p.cmd.Stdin = nil
		}
		done := p.delivery
		p.mu.Unlock()
		if done != nil && <-done != nil {
			p.closeErr = errors.New("could not deliver anonymous configuration")
		}
		clear(p.data)
		p.data = nil
	})
	return p.closeErr
}

// Wait waits for the direct child and closes the delivery. Descendants and
// child output streams require separate lifecycle handling by the caller.
func (p *Command) Wait() error {
	p.mu.Lock()
	if !p.launched || p.waiting {
		p.mu.Unlock()
		return errors.New("anonymous command has not started or is already being waited on")
	}
	p.waiting = true
	p.mu.Unlock()
	waitErr := p.cmd.Wait()
	p.mu.Lock()
	clear(p.input)
	p.input = nil
	p.cmd.Stdin = nil
	p.mu.Unlock()
	return errors.Join(waitErr, p.Close())
}
