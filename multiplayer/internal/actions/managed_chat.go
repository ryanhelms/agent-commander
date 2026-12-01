package actions

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"time"
)

// ValidateManagedChatAnchor pins the receiver to an owner-selected, dedicated
// Claude coordinator. A stopped anchor is a template for managed auto-start.
func ValidateManagedChatAnchor(ctx context.Context, socket, workspace, anchor string) error {
	if !identifier.MatchString(anchor) {
		return ErrInvalid
	}
	client, err := commanderClient(socket)
	if err != nil {
		return err
	}
	defer client.CloseIdleConnections()
	run, err := readRunView(ctx, client, anchor, "?view=workspace-anchor&feature=managed-chat")
	if err != nil {
		return err
	}
	if run.ManagedChatReply != "supported" {
		return errors.New("the running Commander service does not support managed chat replies; reload the candidate service")
	}
	if run.Client != "claude" || run.Coordinator == "" || !filepath.IsAbs(run.Path) ||
		(run.WorkspaceDestination != "" && run.WorkspaceDestination != workspace) {
		return ErrInvalid
	}
	return nil
}

// ManagedChatPing advances one idempotent owner-local reservation. Peer text is
// checked by the caller and never becomes a provider instruction.
func ManagedChatPing(ctx context.Context, socket, id, workspace, anchor string, expires time.Time) (pong, terminal bool) {
	client, err := commanderClient(socket)
	if err != nil {
		return false, false
	}
	defer client.CloseIdleConnections()
	target := workspaceHandoffURL(id)
	view, status := callWorkspaceHandoff(ctx, client, http.MethodGet, target, nil)
	if status == http.StatusNotFound {
		if !expires.After(time.Now()) {
			return false, true
		}
		input, _ := json.Marshal(map[string]any{
			"workspace": workspace, "anchor": anchor, "title": "AC Chat pilot ping",
			"text":      "This is the owner's AC Chat ping pilot. Do no repository work and do not delegate. Call commander_result with result exactly pong, then finish the turn.",
			"autoStart": true, "captureReply": true, "expiresAt": expires,
		})
		view, status = callWorkspaceHandoff(ctx, client, http.MethodPost, target, input)
	}
	if status == http.StatusBadRequest || status == http.StatusForbidden || status == http.StatusNotFound {
		return false, true
	}
	if status/100 != 2 || view == nil {
		return false, false
	}
	return view.Reply == "pong", terminalWorkspaceHandoff(view.State)
}
