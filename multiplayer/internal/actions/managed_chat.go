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
func ValidateManagedChatAnchor(ctx context.Context, socket, workspace, anchor string, answerMessages bool) error {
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
	if run.ManagedChatReply != "supported" || (answerMessages && run.ManagedChatMessages != "supported") ||
		(run.Client == "codex" && answerMessages && run.ManagedChatCodex != "supported") {
		return errors.New("the running Commander service does not support managed chat replies; reload the candidate service")
	}
	if (run.Client != "claude" && !(answerMessages && run.Client == "codex")) || run.Coordinator == "" || !filepath.IsAbs(run.Path) ||
		(run.WorkspaceDestination != "" && run.WorkspaceDestination != workspace) {
		return ErrInvalid
	}
	return nil
}

// ManagedChatTurn advances one idempotent owner-local reservation.
func ManagedChatTurn(ctx context.Context, socket, id, workspace, anchor, message string, answerMessages bool, expires time.Time) (reply string, terminal bool) {
	reply, _, terminal = ManagedChatTurnOutcome(ctx, socket, id, workspace, anchor, message, answerMessages, expires)
	return reply, terminal
}

func ManagedChatTurnOutcome(ctx context.Context, socket, id, workspace, anchor, message string, answerMessages bool, expires time.Time) (reply, failure string, terminal bool) {
	return managedChatTurnOutcome(ctx, socket, id, workspace, anchor, "", message, answerMessages, expires)
}

// ManagedFriendChatTurn uses the app's selected provider and a reply-only worker supplied by the service.
func ManagedFriendChatTurn(ctx context.Context, socket, id, workspace, provider, message string, expires time.Time) (reply, failure string, terminal bool) {
	return managedChatTurnOutcome(ctx, socket, id, workspace, "", provider, message, true, expires)
}

func managedChatTurnOutcome(ctx context.Context, socket, id, workspace, anchor, provider, message string, answerMessages bool, expires time.Time) (reply, failure string, terminal bool) {
	client, err := commanderClient(socket)
	if err != nil {
		return "", "", false
	}
	defer client.CloseIdleConnections()
	target := workspaceHandoffURL(id)
	view, status := callWorkspaceHandoff(ctx, client, http.MethodGet, target, nil)
	if status == http.StatusNotFound {
		if !expires.After(time.Now()) {
			return "", "", true
		}
		input := map[string]any{"workspace": workspace, "anchor": anchor, "autoStart": true, "expiresAt": expires}
		if provider != "" {
			delete(input, "anchor")
			input["chatClient"] = provider
		}
		if answerMessages {
			input["title"], input["text"], input["chatReply"] = "AC Chat reply", message, true
		} else {
			input["title"] = "AC Chat pilot ping"
			input["text"] = "This is the owner's AC Chat ping pilot. Do no repository work and do not delegate. Call commander_result with result exactly pong, then finish the turn."
			input["captureReply"] = true
		}
		body, _ := json.Marshal(input)
		view, status = callWorkspaceHandoff(ctx, client, http.MethodPost, target, body)
	}
	if status == http.StatusBadRequest || status == http.StatusForbidden || status == http.StatusNotFound {
		return "", "", true
	}
	if status/100 != 2 || view == nil {
		return "", "", false
	}
	return view.Reply, view.Failure, terminalWorkspaceHandoff(view.State)
}
