package provider

import (
	"context"
	"errors"
	"io"
	"os"
	"time"

	"agentcommander.network/hostkit/anonymouscommand"
)

const maxMCPConfigBytes = 1 << 20

type agentProcess struct {
	*anonymouscommand.Command
	ctx context.Context
}

func newAgentProcess(ctx context.Context, executable string, data []byte, args ...string) (*agentProcess, error) {
	cmd, err := anonymouscommand.New(ctx, executable, data, maxMCPConfigBytes, args...)
	if err != nil {
		return nil, err
	}
	return &agentProcess{Command: cmd, ctx: ctx}, nil
}

// runOutput owns the child's output pipes. Cmd.Wait may run concurrently with
// reads because these pipes are not created by Cmd.StdoutPipe or StderrPipe.
// Descendants can retain the write ends after the child exits, so draining is
// bounded and cancellation explicitly closes the readers. No descendant is
// assumed to have stopped merely because its inherited pipe was closed.
func (p *agentProcess) runOutput(consume func(io.Reader) error, stderr io.Writer) error {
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
	}
	var childStderr io.Writer
	if stderrWriter != nil {
		childStderr = stderrWriter
	}
	if err := p.SetOutput(stdoutWriter, childStderr); err != nil {
		return err
	}
	if err := p.SetWaitDelay(2 * time.Second); err != nil {
		return err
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
		_ = p.Kill()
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
