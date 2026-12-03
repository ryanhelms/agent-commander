package main

import (
	"context"
	"errors"
	"io"
	"os"
	"time"

	"agentcommander/internal/provider"
)

// The runner invokes this inside an already isolated container. Its stdio is
// the pinned transport to the host, so it must never write status text there.
var workerGatewayStdioCommand = command{
	name: "worker-gateway-stdio",
	run: func(ctx context.Context, _ commandEnv, args []string) error {
		if len(args) != 2 {
			return errors.New("worker-gateway-stdio requires one socket path")
		}
		stream := &gatewayStdio{Reader: os.Stdin, Writer: os.Stdout}
		return provider.RunStdioWorkerGateway(ctx, args[1], os.Getenv(provider.StdioWorkerGatewayCertificate), stream)
	},
}

type gatewayStdio struct {
	io.Reader
	io.Writer
}

func (*gatewayStdio) Close() error {
	_ = os.Stdin.Close()
	return os.Stdout.Close()
}

func (*gatewayStdio) SetReadDeadline(t time.Time) error  { return os.Stdin.SetReadDeadline(t) }
func (*gatewayStdio) SetWriteDeadline(t time.Time) error { return os.Stdout.SetWriteDeadline(t) }
