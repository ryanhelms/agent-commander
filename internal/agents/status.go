// Package agents contains shared client behavior owned by the Agents plugin.
package agents

import (
	"bytes"
	"context"
	"encoding/json"
	"time"

	"agentcommander/internal/localapi"
)

// StatusInput defines the existing managed status options.
type StatusInput struct {
	Seconds        int  `json:"wait_seconds,omitempty" jsonschema:"wait up to 30 seconds for a meaningful run change; zero returns immediately"`
	WaitForWorkers bool `json:"wait_for_workers,omitempty" jsonschema:"when waiting for your delegated workers, return immediately if all their current turns have ended"`
}

// Keep this projection small and stable while workers print output. Console
// subscriptions continue to use the full API response.
func projectStatus(full json.RawMessage) (json.RawMessage, error) {
	var status struct {
		ID            string            `json:"id"`
		Project       string            `json:"project"`
		Path          string            `json:"path"`
		Task          string            `json:"task"`
		Client        string            `json:"client"`
		CoordinatorID string            `json:"coordinator_id"`
		Status        string            `json:"status"`
		Integrations  []json.RawMessage `json:"integrations,omitempty"`
		Workers       []struct {
			ID         string          `json:"id"`
			ParentID   string          `json:"parent_id,omitempty"`
			Role       string          `json:"role"`
			Name       string          `json:"name"`
			Task       string          `json:"task"`
			State      string          `json:"state"`
			Host       string          `json:"host,omitempty"`
			Connection string          `json:"connection,omitempty"`
			Worktree   string          `json:"worktree,omitempty"`
			Result     string          `json:"result,omitempty"`
			Error      string          `json:"error,omitempty"`
			Handoff    json.RawMessage `json:"handoff,omitempty"`
			Control    *struct {
				Held bool `json:"held"`
			} `json:"control,omitempty"`
		} `json:"workers"`
		Requests []struct {
			ID       string `json:"id"`
			WorkerID string `json:"worker_id"`
			Question string `json:"question"`
			Status   string `json:"status"`
			Answer   string `json:"answer,omitempty"`
			Delivery string `json:"delivery,omitempty"`
			Choices  []struct {
				ID    string `json:"id"`
				Label string `json:"label"`
			} `json:"choices,omitempty"`
		} `json:"requests"`
	}
	if err := json.Unmarshal(full, &status); err != nil {
		return nil, err
	}
	return json.Marshal(status)
}

func RunStatus(ctx context.Context, c *localapi.Client, path, actor string, in StatusInput) (json.RawMessage, error) {
	fetch := func(ctx context.Context) (json.RawMessage, error) {
		full, err := c.Do(ctx, "GET", path, nil)
		if err != nil {
			return nil, err
		}
		return projectStatus(full)
	}
	first, err := fetch(ctx)
	if err != nil || in.Seconds <= 0 {
		return first, err
	}
	if in.WaitForWorkers {
		unfinished, err := hasUnsettledDelegationTurns(first, actor)
		if err != nil || !unfinished {
			return first, err
		}
	}
	waitCtx, cancel := context.WithTimeout(ctx, time.Duration(min(in.Seconds, 30))*time.Second)
	defer cancel()
	poll := time.NewTicker(700 * time.Millisecond)
	defer poll.Stop()
	for {
		select {
		case <-waitCtx.Done():
			return first, ctx.Err()
		case <-poll.C:
			next, err := fetch(waitCtx)
			if waitCtx.Err() != nil {
				return first, ctx.Err()
			}
			if err != nil || !bytes.Equal(next, first) {
				return next, err
			}
		}
	}
}

func hasUnsettledDelegationTurns(status json.RawMessage, actor string) (bool, error) {
	var snapshot struct {
		Workers []struct {
			ParentID string `json:"parent_id"`
			State    string `json:"state"`
		} `json:"workers"`
	}
	if err := json.Unmarshal(status, &snapshot); err != nil {
		return false, err
	}
	for _, worker := range snapshot.Workers {
		if worker.ParentID != actor {
			continue
		}
		switch worker.State {
		case "idle", "completed", "failed", "stopped":
		default:
			return true, nil
		}
	}
	return false, nil
}
