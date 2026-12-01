package provider

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"agent-acp.local/sdks/go/runtime"
	"agentcommander/internal/harness"
	"agentcommander/internal/service"
)

type claudeCredentialScope struct {
	command, adapter, node, cwd string
	env                         []string
	values                      map[string]string
}

// The pinned npm adapter applies its SDK's machine-policy environment before
// serving ACP. Its --cli path uses the same native executable resolver but
// skips that overlay. Bind only when those environments provably agree.
const claudeCredentialPolicyProof = `
import {createRequire} from "node:module";
import {pathToFileURL} from "node:url";
const require = createRequire(process.argv[1]);
const pkg = require("../package.json");
if (pkg.name !== "@agentclientprotocol/claude-agent-acp" || pkg.version !== "0.109.1") process.exit(1);
const sdk = await import(pathToFileURL(require.resolve("@anthropic-ai/claude-agent-sdk")));
const settings = await sdk.resolveSettings({settingSources: []});
if (!settings.effective || settings.machinePolicy?.didNotLoad?.length ||
    Object.keys(settings.effective.env ?? {}).length) process.exit(1);
`

func (j job) claudeCredentialBinding(config runtime.Config) *claudeCredentialScope {
	if j.Harness != "claude" || j.Codex != nil || j.SSH != nil || remoteLaunch(j.Worker) ||
		j.RegisteredACP != nil || j.BuiltinInstance != "" || j.FocusedProof || j.Worker.ChatReplyOnly ||
		j.ACPBroker != nil || config.HarnessInstance != service.LocalClaudeHarness || config.Command != j.Adapter ||
		!filepath.IsAbs(config.Command) || !filepath.IsAbs(config.WorkingDirectory) || len(config.Args) != 0 ||
		!tmuxPaneID.MatchString(os.Getenv("TMUX_PANE")) {
		return nil
	}

	adapter, err := filepath.EvalSymlinks(config.Command)
	if err != nil || filepath.Base(adapter) != "index.js" || filepath.Base(filepath.Dir(adapter)) != "dist" {
		return nil
	}
	info, err := os.Stat(adapter)
	if err != nil || !info.Mode().IsRegular() {
		return nil
	}
	file, err := os.Open(adapter)
	if err != nil {
		return nil
	}
	var header [len("#!/usr/bin/env node\n")]byte
	_, err = io.ReadFull(file, header[:])
	_ = file.Close()
	if err != nil || string(header[:]) != "#!/usr/bin/env node\n" {
		return nil
	}

	// Match the ACP runtime's subprocess environment, including overrides
	// with empty values and the PWD associated with its working directory.
	command := exec.Command(config.Command)
	command.Dir = config.WorkingDirectory
	env := command.Environ()
	values := make(map[string]string, len(env)+len(config.Env))
	for _, entry := range env {
		if key, value, ok := strings.Cut(entry, "="); ok {
			values[key] = value
		}
	}
	for key, value := range config.Env {
		values[key] = value
		env = append(env, key+"="+value)
	}
	if node := claudeCredentialNode(values["PATH"], command.Dir); node != "" {
		return &claudeCredentialScope{command: config.Command, adapter: adapter, node: node,
			cwd: command.Dir, env: env, values: values}
	}
	return nil
}

func claudeCredentialNode(path, cwd string) string {
	for _, dir := range filepath.SplitList(path) {
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(cwd, dir)
		}
		if node, err := exec.LookPath(filepath.Join(dir, "node")); err == nil {
			return node
		}
	}
	return ""
}

func (s *claudeCredentialScope) profile() string {
	return harness.ManagedClaudeProfileID(s.values["HOME"], s.values["CLAUDE_CONFIG_DIR"],
		func(key string) string { return s.values[key] })
}

func (s *claudeCredentialScope) attestProfile(ctx context.Context) string {
	if s == nil {
		return ""
	}
	profile := s.profile()
	if profile == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	proof := s.commandContext(ctx, s.node, "--input-type=module", "-e", claudeCredentialPolicyProof, s.adapter)
	if proof.Run() != nil {
		return ""
	}
	return profile
}

func (s *claudeCredentialScope) confirmsStoredSignIn(ctx context.Context, profile string) bool {
	if s == nil || profile == "" || s.attestProfile(ctx) != profile {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	cmd := s.commandContext(ctx, s.command, "--cli", "auth", "status", "--json")
	var output authStatusOutput
	cmd.Stdout = &output
	if cmd.Run() != nil || output.exceeded || ctx.Err() != nil {
		return false
	}
	var status struct {
		LoggedIn     bool   `json:"loggedIn"`
		AuthMethod   string `json:"authMethod"`
		Provider     string `json:"apiProvider"`
		APIKeySource string `json:"apiKeySource"`
		ExpiresAt    string `json:"loginExpiresAt"`
	}
	if json.Unmarshal(output.buffer.Bytes(), &status) != nil || !status.LoggedIn ||
		status.AuthMethod != "claude.ai" || status.Provider != "firstParty" || status.APIKeySource != "" {
		return false
	}
	if status.ExpiresAt != "" {
		expiry, err := time.Parse(time.RFC3339Nano, status.ExpiresAt)
		if err != nil || !expiry.After(time.Now()) {
			return false
		}
	}
	return s.profile() == profile
}

func (s *claudeCredentialScope) commandContext(ctx context.Context, executable string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, executable, args...)
	cmd.Dir, cmd.Env = s.cwd, s.env
	cmd.WaitDelay = 100 * time.Millisecond
	// The adapter delegates --cli to a child. Cancel the disposable process
	// group so a native command cannot survive a timed-out proof.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	return cmd
}
