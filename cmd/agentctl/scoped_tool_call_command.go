package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"agentcommander/internal/localapi"
	"golang.org/x/sys/unix"
)

// The service applies its own smaller limit to the serialized invocation.
// This bound also prevents an indefinitely growing stdin from using all memory.
const scopedToolStdinLimit = 1 << 20

var callToolCommand = command{
	name:  "call-tool",
	usage: "  agentctl call-tool                     Call a scoped tool using JSON on stdin",
	run: func(ctx context.Context, env commandEnv, args []string) error {
		if len(args) != 1 {
			return errors.New("usage: agentctl call-tool < invocation.json")
		}
		return callTool(ctx, env.api, os.Getenv("AGENT_COMMANDER_RUN_ID"), os.Getenv("AGENT_COMMANDER_WORKER_ID"), cancellableStdin{ctx: ctx, file: os.Stdin}, os.Stdout)
	},
}

// Poll before reading inherited stdin: closing a blocking inherited pipe from
// another goroutine does not reliably interrupt its read on every platform.
// Polling avoids a stranded read goroutine and never closes a caller's reader.
type cancellableStdin struct {
	ctx  context.Context
	file *os.File
}

func (r cancellableStdin) Read(p []byte) (int, error) {
	for {
		if err := r.ctx.Err(); err != nil {
			return 0, err
		}
		fd := r.file.Fd()
		if fd == ^uintptr(0) {
			return 0, os.ErrClosed
		}
		fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
		_, err := unix.Poll(fds, 100)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return 0, err
		}
		if fds[0].Revents&unix.POLLNVAL != 0 {
			return 0, os.ErrInvalid
		}
		if fds[0].Revents&(unix.POLLIN|unix.POLLHUP|unix.POLLERR) != 0 {
			if err := r.ctx.Err(); err != nil {
				return 0, err
			}
			return r.file.Read(p)
		}
	}
}

func callTool(ctx context.Context, client *localapi.Client, runID, workerID string, input io.Reader, output io.Writer) error {
	run, err := localapi.Segment(runID)
	if err != nil {
		return errors.New("call-tool needs a Commander-managed run identity")
	}
	worker, err := localapi.Segment(workerID)
	if err != nil {
		return errors.New("call-tool needs a Commander-managed worker identity")
	}
	raw, err := io.ReadAll(io.LimitReader(input, scopedToolStdinLimit+1))
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return err
	}
	if len(raw) > scopedToolStdinLimit {
		return errors.New("tool invocation exceeds stdin size limit")
	}
	if !json.Valid(raw) {
		return errors.New("stdin must contain one JSON tool invocation")
	}
	// The existing route validates the invocation and its dynamic arguments.
	// RawMessage preserves numeric values instead of converting through float64.
	result, err := client.CallScopedTool(ctx, "/v1/runs/"+run+"/workers/"+worker+"/tools/calls", json.RawMessage(raw))
	if err != nil {
		return err
	}
	var pretty bytes.Buffer
	if err := json.Indent(&pretty, result, "", "  "); err != nil {
		return err
	}
	_, err = fmt.Fprintln(output, pretty.String())
	return err
}
