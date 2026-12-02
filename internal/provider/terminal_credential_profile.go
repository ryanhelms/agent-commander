package provider

import (
	"context"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"time"

	"agentcommander/internal/harness"
)

const workerCredentialProfileOption = "@commander-credential-profile"

var tmuxPaneID = regexp.MustCompile(`^%[0-9]+$`)
var credentialProfileID = regexp.MustCompile(`^[0-9a-f]{64}$`)

// managedCredentialProfile applies only to the native local Codex runner.
func (j job) managedCredentialProfile() string {
	if j.Codex == nil || j.Harness != "codex" || j.SSH != nil || remoteLaunch(j.Worker) || j.BuiltinInstance != "" ||
		j.RegisteredACP != nil || j.FocusedProof || j.Worker.ChatReplyOnly {
		return ""
	}
	return harness.ManagedCodexProfileID(j.Codex.Profile)
}

// recordWorkerCredentialProfile is best effort, since absence only leaves
// the worker unflagged. Bind the option to our actual pane and process, not
// a session name that a later launch could reuse.
func (j job) recordWorkerCredentialProfile(ctx context.Context, profile string) {
	paneID := os.Getenv("TMUX_PANE")
	if !tmuxPaneID.MatchString(paneID) || !credentialProfileID.MatchString(profile) || j.Label == "" {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	pid := strconv.Itoa(os.Getpid())
	local := Local{label: j.Label}
	pane, err := local.resolveWorkerPane(ctx, j.Worker.ID)
	if err != nil || pane.id != paneID || pane.pid != pid || pane.dead != "0" {
		return
	}
	_ = exec.CommandContext(ctx, pane.tmux, "-N", "-L", j.Label, "set-option", "-p", "-t", paneID,
		workerCredentialProfileOption, pid+":"+profile).Run()
}
