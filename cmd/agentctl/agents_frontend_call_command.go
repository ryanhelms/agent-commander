package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"agentcommander/internal/frontendtools"
	"agentcommander/internal/localapi"
)

const frontendCallStdinLimit = 1 << 20

var callFrontendCommand = command{
	name:  "call-frontend",
	usage: "  agentctl call-frontend                 Call a follow-up tool using JSON on stdin",
	run: func(ctx context.Context, env commandEnv, args []string) error {
		if len(args) != 1 {
			return errors.New("usage: agentctl call-frontend < invocation.json")
		}
		return callFrontend(ctx, env.api, os.Getenv("AGENT_COMMANDER_WORKER_ID"), os.Getenv("AGENT_COMMANDER_TOKEN"), cancellableStdin{ctx: ctx, file: os.Stdin}, os.Stdout)
	},
}

func callFrontend(ctx context.Context, c *localapi.Client, workerID, token string, input io.Reader, output io.Writer) error {
	worker, err := localapi.Segment(workerID)
	if err != nil || token == "" {
		return errors.New("call-frontend needs a Commander-managed worker identity and credential")
	}
	raw, err := io.ReadAll(io.LimitReader(input, frontendCallStdinLimit+1))
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return err
	}
	if len(raw) > frontendCallStdinLimit {
		return errors.New("frontend invocation exceeds stdin size limit")
	}
	if err := validateFrontendInvocation(raw); err != nil {
		return err
	}
	result, err := frontendtools.CallFromCLI(ctx, c, "/v1/workers/"+worker, json.RawMessage(raw))
	if err != nil {
		return err
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		return fmt.Errorf("frontend call %s result could not be written; the app action may have occurred: %w", result.CallID, err)
	}
	encoded = append(encoded, '\n')
	// Go normally terminates on a broken stdout pipe. While this command
	// writes a completed app result, receive SIGPIPE so the write returns EPIPE
	// and the caller can report the accepted call ID on stderr instead.
	if file, ok := output.(*os.File); ok && file.Fd() == 1 {
		brokenPipe := make(chan os.Signal, 1)
		signal.Notify(brokenPipe, syscall.SIGPIPE)
		defer signal.Stop(brokenPipe)
	}
	n, err := output.Write(encoded)
	if err == nil && n != len(encoded) {
		err = io.ErrShortWrite
	}
	if err != nil {
		return fmt.Errorf("frontend call %s result could not be written; the app action may have occurred: %w", result.CallID, err)
	}
	if result.Error != "" {
		return errors.New("frontend tool returned an error")
	}
	return nil
}

// Keep the original JSON for the service while requiring the same named
// envelope fields advertised by the MCP tool. Duplicate top-level keys are
// rejected because their intended value is ambiguous.
func validateFrontendInvocation(raw []byte) error {
	invalid := errors.New("stdin must contain one frontend invocation with name and object arguments")
	if !json.Valid(raw) {
		return invalid
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	tok, err := d.Token()
	if err != nil || tok != json.Delim('{') {
		return invalid
	}
	seen := make(map[string]bool, 2)
	for d.More() {
		tok, err = d.Token()
		if err != nil {
			return invalid
		}
		key, ok := tok.(string)
		if !ok || seen[key] || (key != "name" && key != "arguments") {
			return invalid
		}
		seen[key] = true
		var value json.RawMessage
		if d.Decode(&value) != nil {
			return invalid
		}
		switch key {
		case "name":
			var name *string
			if json.Unmarshal(value, &name) != nil || name == nil {
				return invalid
			}
		case "arguments":
			if value = bytes.TrimSpace(value); len(value) == 0 || value[0] != '{' {
				return invalid
			}
		}
	}
	if _, err := d.Token(); err != nil || !seen["name"] || !seen["arguments"] {
		return invalid
	}
	return nil
}
