package main

import (
	"errors"
	"flag"
	"io"
	"net/http"
	"strings"
	"unicode/utf8"

	"agentcommander/internal/agentsoperations"
)

var runProtectedCommand = command{
	name: "run-protected",
	usage: `  agentctl run-protected [--client ID] [--idempotency-key KEY] PROJECT_ID TASK...
                                         Request a protected run (currently unavailable)`,
	call: func(args []string) (apiCall, error) {
		if len(args) == 0 {
			return apiCall{}, errInvalidArgs
		}
		for _, arg := range args {
			if !utf8.ValidString(arg) {
				return apiCall{}, errors.New("protected run arguments must be valid UTF-8")
			}
		}
		flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
		flags.SetOutput(io.Discard)
		client := flags.String("client", "", "")
		key := flags.String("idempotency-key", "", "")
		if err := flags.Parse(args[1:]); err != nil {
			return apiCall{}, errInvalidArgs
		}
		positional := flags.Args()
		if len(positional) < 2 {
			return apiCall{}, errInvalidArgs
		}
		body, err := agentsoperations.ProtectedRunBody(agentsoperations.ProtectedRunInput{ProjectID: positional[0], Task: strings.Join(positional[1:], " "), Client: *client, Key: *key})
		if err != nil {
			return apiCall{}, err
		}
		refusal := agentsoperations.ProtectedRunRefusal()
		return apiCall{method: http.MethodPost, path: agentsoperations.ProtectedRunPath, input: body, ownerOnly: true, once: true, refusal: &refusal, validateResponse: agentsoperations.ValidateProtectedRunResponse}, nil
	},
}
