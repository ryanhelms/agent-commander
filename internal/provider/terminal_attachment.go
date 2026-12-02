package provider

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"agentcommander/internal/service"
)

var tmuxSessionID = regexp.MustCompile(`^\$[0-9]+$`)

func (l *Local) ResolveTerminal(ctx context.Context, workerID string) (service.TerminalAttachment, error) {
	pane, err := l.resolveWorkerPane(ctx, workerID)
	return pane.terminal, err
}

type workerPane struct {
	terminal            service.TerminalAttachment
	tmux, id, pid, dead string
	binding             string
}

func (l *Local) resolveWorkerPane(ctx context.Context, workerID string) (workerPane, error) {
	var target workerPane
	if !validID.MatchString(workerID) {
		return target, errors.New("invalid managed worker ID")
	}
	tmux, err := TmuxExecutable()
	if err != nil {
		return target, err
	}
	// Inspect the selected pane and its enclosing session in one server command.
	// -N prevents lookup from creating a new server when the original exits.
	// -u preserves Unicode in the socket path and launch command under a C locale.
	const format = "#{session_name}\t#{session_id}\t#{socket_path}\t#{session_windows}\t#{window_panes}\t#{window_linked}\t#{pane_start_command}" +
		"\t#{pane_id}\t#{pane_pid}\t#{pane_dead}\t#{" + workerCredentialProfileOption + "}"
	raw, err := exec.CommandContext(ctx, tmux, "-u", "-N", "-L", l.label, "display-message", "-p", "-t", "="+workerID+":", format).Output()
	if err != nil {
		return target, err
	}
	fields := strings.SplitN(strings.TrimSuffix(string(raw), "\n"), "\t", 11)
	if len(fields) != 11 || fields[0] != workerID || !tmuxSessionID.MatchString(fields[1]) ||
		!filepath.IsAbs(fields[2]) || strings.ContainsAny(fields[2], "\r\n") ||
		fields[3] != "1" || fields[4] != "1" || fields[5] != "0" {
		return target, errors.New("expected a dedicated single-pane worker session")
	}
	// A pane may have been moved here from another worker. Its original launch
	// argv survives the runner deleting launch.json, even on pre-viewer sessions.
	// tmux may quote an argument containing spaces when rendering the command.
	command := strings.TrimRight(fields[6], "\"'")
	if !strings.Contains(command, " runner ") || !strings.HasSuffix(command, "/jobs/"+workerID+"/launch.json") {
		return target, errors.New("selected pane does not belong to the original worker")
	}
	target.terminal = service.TerminalAttachment{WorkerID: workerID, SocketPath: fields[2], SessionID: fields[1]}
	target.tmux, target.id, target.pid, target.dead, target.binding = tmux, fields[7], fields[8], fields[9], fields[10]
	return target, nil
}

// ResolveWorkerCredentialProfile reads the opaque profile of the original,
// live managed runner. A retained pane option from an earlier process cannot
// bind its replacement.
func (l *Local) ResolveWorkerCredentialProfile(ctx context.Context, workerID string) (string, error) {
	pane, err := l.resolveWorkerPane(ctx, workerID)
	if err != nil {
		return "", err
	}
	boundPID, profile, _ := strings.Cut(pane.binding, ":")
	pid, err := strconv.Atoi(pane.pid)
	if pane.dead != "0" || err != nil || pid <= 0 || boundPID != pane.pid || !credentialProfileID.MatchString(profile) {
		return "", errors.New("the worker has no live credential profile binding")
	}
	return profile, nil
}
