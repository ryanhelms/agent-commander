// Package needsyou supplies shared client behavior for addressed requests.
package needsyou

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"time"

	"agentcommander/internal/localapi"
)

// WaitQuestion polls the existing question route until it settles or the
// bounded wait expires. workerPath is the caller's already-validated worker
// route; the service authenticates and authorizes every read. Persistent SSH
// waits retry transport errors, and can return the last observed pending
// snapshot on timeout. That snapshot is not a new authorization decision.
func WaitQuestion(ctx context.Context, client *localapi.Client, workerPath, request string, seconds int, persistent bool) (json.RawMessage, error) {
	id, err := localapi.Segment(request)
	if err != nil {
		return nil, err
	}
	waitCtx, cancel := context.WithTimeout(ctx, waitDuration(seconds))
	defer cancel()
	ticker := time.NewTicker(450 * time.Millisecond)
	defer ticker.Stop()
	var last json.RawMessage
	finish := func() (json.RawMessage, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if last != nil {
			return last, nil
		}
		return nil, waitCtx.Err()
	}
	for {
		if waitCtx.Err() != nil {
			return finish()
		}
		b, err := client.Do(waitCtx, "GET", workerPath+"/questions/"+id, nil)
		if waitCtx.Err() != nil {
			return finish()
		}
		if err != nil {
			var transport *url.Error
			if !persistent || !errors.As(err, &transport) {
				return nil, err
			}
		} else {
			var q struct {
				Status string `json:"status"`
			}
			if err := json.Unmarshal(b, &q); err != nil {
				return nil, err
			}
			if q.Status != "pending" {
				return b, nil
			}
			last = b
		}
		select {
		case <-waitCtx.Done():
			return finish()
		case <-ticker.C:
		}
	}
}

func waitDuration(seconds int) time.Duration {
	if seconds <= 0 {
		seconds = 15
	}
	if seconds > 45 {
		seconds = 45
	}
	return time.Duration(seconds) * time.Second
}
