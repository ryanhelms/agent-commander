package main

import (
	"context"
	"errors"
	"io"
	"os"
	"os/signal"
	"syscall"

	"agentcommander/internal/localapi"
	"agentcommander/internal/networkclient"
)

// This is a CLI stdin bound, not the device's separately enforced encoded-body limit.
const networkSubmitStdinLimit = 16 << 20

var networkSubmitCommand = command{
	name:  "network-submit",
	usage: "  agentctl network-submit               Submit a coordinator operation from JSON on stdin",
	run: func(ctx context.Context, _ commandEnv, args []string) error {
		if len(args) != 1 {
			return errors.New("usage: agentctl network-submit < submission.json")
		}
		if os.Getenv("AGENT_COMMANDER_ROLE") != "coordinator" {
			return errors.New("network submit needs a Commander-managed coordinator")
		}
		actor, err := localapi.Segment(os.Getenv("AGENT_COMMANDER_WORKER_ID"))
		if err != nil {
			return errors.New("network submit needs a Commander-managed worker identity")
		}
		run, err := localapi.Segment(os.Getenv("AGENT_COMMANDER_RUN_ID"))
		token := os.Getenv("AGENT_COMMANDER_TOKEN")
		if err != nil || token == "" {
			return errors.New("missing Commander run identity or scoped credential")
		}
		socket, err := networkclient.Socket(os.Getenv("COMMANDER_NETWORK_SOCKET"))
		if err != nil {
			return err
		}
		return networkSubmit(ctx, localapi.New(socket, token), run, actor, cancellableStdin{ctx: ctx, file: os.Stdin}, os.Stdout)
	},
}

func networkSubmit(ctx context.Context, client *localapi.Client, run, actor string, input io.Reader, output io.Writer) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	raw, err := io.ReadAll(io.LimitReader(input, networkSubmitStdinLimit+1))
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return err
	}
	if len(raw) > networkSubmitStdinLimit {
		return errors.New("network submission exceeds stdin size limit")
	}
	submission, err := networkclient.BindSubmit(raw)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// Once the request is attempted, even a connection failure or cancellation
	// may follow device acceptance. Preserve the supplied ID for reconciliation.
	uncertain := func(err error) error { return networkclient.SubmitAttemptError(submission.ID, err) }
	result, err := client.Coordinator(ctx, "submit", run, actor, submission)
	if err != nil {
		return uncertain(err)
	}
	// As with call-frontend, report a broken stdout instead of terminating on
	// SIGPIPE before the caller can see the receipt ID on stderr.
	if file, ok := output.(*os.File); ok && file.Fd() == 1 {
		brokenPipe := make(chan os.Signal, 1)
		signal.Notify(brokenPipe, syscall.SIGPIPE)
		defer signal.Stop(brokenPipe)
	}
	n, err := output.Write(result)
	if err == nil && n != len(result) {
		err = io.ErrShortWrite
	}
	if err != nil {
		return uncertain(err)
	}
	return nil
}
