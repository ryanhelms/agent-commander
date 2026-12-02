// Package frontendtools implements the managed frontend call lifecycle.
package frontendtools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"agentcommander/internal/localapi"
)

// Result retains both text fields returned by the app. A nonempty Error is an
// app result, distinct from an error communicating with the service.
type Result struct {
	Content string `json:"content"`
	Error   string `json:"error"`
	CallID  string `json:"-"`
}

type callStatus struct {
	ID     string  `json:"id"`
	Result *Result `json:"result"`
}

// Call uses the existing worker-scoped service routes. The service authorizes
// the caller and validates the tool and arguments. Input must already satisfy
// the calling adapter's frontend invocation schema.
func Call(ctx context.Context, c *localapi.Client, workerPath string, input json.RawMessage) (Result, error) {
	return call(ctx, c, workerPath, input, false)
}

// CallFromCLI also treats signal.NotifyContext's signal-specific cancellation
// cause as an explicit cancellation. MCP retains its stricter peer-loss rule.
func CallFromCLI(ctx context.Context, c *localapi.Client, workerPath string, input json.RawMessage) (Result, error) {
	return call(ctx, c, workerPath, input, true)
}

func call(ctx context.Context, c *localapi.Client, workerPath string, input json.RawMessage, signalCancellation bool) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 65*time.Second)
	defer cancel()
	path := workerPath + "/frontend-tools"
	// Once creation starts, keep the request alive briefly to recover its ID
	// even if the original caller cancels while the service accepts it.
	createCtx, stopCreate := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	raw, err := c.Do(createCtx, "POST", path+"/calls", input)
	stopCreate()
	if err != nil {
		var refusal *localapi.ResponseError
		if errors.As(err, &refusal) {
			return Result{}, err
		}
		return Result{}, fmt.Errorf("frontend call delivery is unconfirmed: %w", err)
	}
	var call callStatus
	if err := json.Unmarshal(raw, &call); err != nil {
		return Result{}, err
	}
	id, err := localapi.Segment(call.ID)
	if err != nil {
		return Result{}, err
	}
	callPath := path + "/calls/" + id
	defer func() {
		cause := context.Cause(ctx)
		// Go 1.26.0 signal causes do not match context.Canceled with errors.Is.
		// The CLI uses cancellation for user signals; MCP retains its cause check.
		if cause == context.Canceled || (signalCancellation && ctx.Err() == context.Canceled) {
			retire, done := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
			defer done()
			_, _ = c.Do(retire, "POST", callPath+"/cancel", nil)
		}
	}()
	ticker := time.NewTicker(350 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return Result{}, ctx.Err()
		case <-ticker.C:
		}
		raw, err = c.Do(ctx, "GET", callPath, nil)
		if err != nil {
			return Result{}, fmt.Errorf("frontend call %s result delivery is unconfirmed: %w", id, err)
		}
		if err := json.Unmarshal(raw, &call); err != nil {
			return Result{}, err
		}
		if call.Result != nil {
			result := *call.Result
			result.CallID = id
			return result, nil
		}
	}
}
