package provider

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"runtime"
	"sync"
	"time"
)

const maxMCPConfigBytes = 1 << 20

// agentProcess owns the pipe until Close. The caller must close it even if
// the command is never started or setup fails before Start.
type agentProcess struct {
	*exec.Cmd
	ctx            context.Context
	reader, writer *os.File
	data           []byte
	delivery       chan error
	closeOnce      sync.Once
	deliveryErr    error
}

func newAgentProcess(ctx context.Context, executable string, data []byte, args ...string) (*agentProcess, error) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		return nil, errors.New("anonymous MCP configuration is unsupported on this platform")
	}
	if len(data) == 0 || len(data) > maxMCPConfigBytes {
		return nil, errors.New("MCP configuration exceeds the supported size")
	}
	reader, writer, err := os.Pipe()
	if err != nil {
		return nil, errors.New("cannot create anonymous MCP configuration")
	}
	cmd := exec.CommandContext(ctx, executable, args...)
	cmd.ExtraFiles = []*os.File{reader} // child descriptor 3
	return &agentProcess{Cmd: cmd, ctx: ctx, reader: reader, writer: writer, data: data}, nil
}

// Start transfers the read end to the child before the writer begins; writing
// before Start could deadlock when the configuration exceeds pipe capacity.
func (p *agentProcess) Start() error {
	if err := p.Cmd.Start(); err != nil {
		p.Close()
		return err
	}
	_ = p.reader.Close()
	p.delivery = make(chan error, 1)
	go func() {
		n, err := p.writer.Write(p.data)
		if err == nil && n != len(p.data) {
			err = io.ErrShortWrite
		}
		_ = p.writer.Close()
		p.delivery <- err
	}()
	return nil
}

// Close interrupts a blocked writer even when a descendant retains the read
// end. Its error does not reveal configuration contents.
func (p *agentProcess) Close() error {
	p.closeOnce.Do(func() {
		_ = p.reader.Close()
		_ = p.writer.Close()
		if p.delivery != nil && <-p.delivery != nil {
			p.deliveryErr = errors.New("could not deliver anonymous MCP configuration")
		}
		p.data = nil
	})
	return p.deliveryErr
}

func (p *agentProcess) Wait() error {
	waitErr := p.Cmd.Wait()
	deliveryErr := p.Close()
	return errors.Join(waitErr, deliveryErr)
}

// runOutput owns the child's output pipes. Cmd.Wait may run concurrently with
// reads because these pipes are not created by Cmd.StdoutPipe or StderrPipe.
// Descendants can retain the write ends after the child exits, so draining is
// bounded and cancellation explicitly closes the readers. No descendant is
// assumed to have stopped merely because its inherited pipe was closed.
func (p *agentProcess) runOutput(consume func(io.Reader) error, stderr io.Writer) error {
	if p.Cmd.Stdout != nil || p.Cmd.Stderr != nil {
		return errors.New("provider output is already configured")
	}
	stdout, stdoutWriter, err := os.Pipe()
	if err != nil {
		return err
	}
	defer stdout.Close()
	defer stdoutWriter.Close()
	var stderrReader, stderrWriter *os.File
	if stderr != nil {
		stderrReader, stderrWriter, err = os.Pipe()
		if err != nil {
			return err
		}
		defer stderrReader.Close()
		defer stderrWriter.Close()
		p.Cmd.Stderr = stderrWriter
	}
	p.Cmd.Stdout = stdoutWriter
	if p.Cmd.WaitDelay == 0 {
		p.Cmd.WaitDelay = 2 * time.Second
	}
	if err := p.Start(); err != nil {
		return err
	}
	_ = stdoutWriter.Close()
	stderrDone := make(chan struct{})
	if stderrReader == nil {
		close(stderrDone)
	} else {
		_ = stderrWriter.Close()
		go func() {
			_, _ = io.Copy(stderr, stderrReader)
			close(stderrDone)
		}()
	}
	readDone := make(chan struct{})
	streamsDone := make(chan struct{})
	go func() { <-readDone; <-stderrDone; close(streamsDone) }()
	stopWatch, watchDone := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(watchDone)
		select {
		case <-p.ctx.Done():
			_ = stdout.Close()
			if stderrReader != nil {
				_ = stderrReader.Close()
			}
			_ = p.Close()
		case <-stopWatch:
		}
	}()
	type waitResult struct {
		err       error
		truncated bool
	}
	waitDone := make(chan waitResult, 1)
	go func() {
		result := waitResult{err: p.Wait()}
		timer := time.NewTimer(2 * time.Second)
		defer timer.Stop()
		select {
		case <-streamsDone:
		case <-timer.C:
			result.truncated = true
			_ = stdout.Close()
			if stderrReader != nil {
				_ = stderrReader.Close()
			}
			<-streamsDone
		}
		waitDone <- result
	}()
	readErr := consume(stdout)
	close(readDone)
	if readErr != nil && p.ctx.Err() == nil {
		_ = stdout.Close()
		if stderrReader != nil {
			_ = stderrReader.Close()
		}
		_ = p.Process.Kill()
	}
	result := <-waitDone
	close(stopWatch)
	<-watchDone
	if err := p.ctx.Err(); err != nil {
		return err
	}
	if result.truncated {
		return errors.New("provider output remained open after exit; output may be incomplete")
	}
	if readErr != nil {
		return readErr
	}
	return result.err
}
