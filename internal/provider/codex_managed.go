package provider

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"agentcommander/internal/service"
	"agentcommander/internal/worktrees"

	model "agent-acp.local/sdks/go/model"
	"agent-acp.local/sdks/go/runtime"
)

type managedCodex struct {
	Profile, Executable string
}

const codexCodingVersion = "codex-cli 0.171.0"

func (m managedCodex) checkCodingVersion(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, m.Executable, "--version").Output()
	if err != nil || strings.TrimSpace(string(output)) != codexCodingVersion {
		return fmt.Errorf("managed Codex coding requires %s", codexCodingVersion)
	}
	return nil
}

// Check the native sign-in without opening a thread or reading credentials.
// Delegation calls this on the admission path, so bound the subprocess wait.
func (m managedCodex) checkLogin() error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, m.Executable, "login", "status")
	cmd.Dir = m.Profile
	cmd.Env = append(cmd.Environ(), "CODEX_HOME="+m.Profile)
	cmd.WaitDelay = 100 * time.Millisecond
	var output authStatusOutput
	cmd.Stdout, cmd.Stderr = &output, &output
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return errors.New("the managed Codex sign-in check timed out")
		}
		var exit *exec.ExitError
		if !output.exceeded && errors.As(err, &exit) && exit.ExitCode() == 1 {
			for _, line := range strings.Split(output.buffer.String(), "\n") {
				if strings.TrimSuffix(line, "\r") == "Not logged in" {
					return errors.New("the managed Codex profile is signed out; sign in to that profile before launching")
				}
			}
		}
		return errors.New("could not check managed Codex sign-in")
	}
	return nil
}

func (m managedCodex) readHistory(cwd string) func(context.Context, *model.ReadHistoryRequest) (*model.ReadHistoryResponse, error) {
	return func(ctx context.Context, req *model.ReadHistoryRequest) (*model.ReadHistoryResponse, error) {
		binary, err := os.Executable()
		if err != nil {
			return nil, err
		}
		cmd := exec.CommandContext(ctx, binary, "runner-history")
		cmd.Env = append(cmd.Environ(), "CODEX_HOME="+m.Profile, "CODEX_PATH="+m.Executable)
		return readHistoryProcess(cmd, cwd, req.GetSession(), req)
	}
}

func configuredManagedCodex() (managedCodex, error) {
	profile, err := managedCodexProfile()
	if err != nil {
		return managedCodex{}, err
	}
	binary, err := localAdapter("codex", "AGENT_COMMANDER_CODEX")
	if err != nil {
		return managedCodex{}, err
	}
	return managedCodex{profile, binary}, nil
}

func managedCodexProfile() (string, error) {
	profile := os.Getenv("AGENT_COMMANDER_CODEX_PROFILE")
	if !filepath.IsAbs(profile) {
		return "", errors.New("managed Codex requires AGENT_COMMANDER_CODEX_PROFILE to point to a dedicated signed-in profile")
	}
	profile, err := filepath.EvalSymlinks(profile)
	if err != nil {
		return "", errors.New("the managed Codex profile directory is unavailable")
	}
	info, err := os.Stat(profile)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return "", errors.New("managed Codex requires a private, dedicated profile directory")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	defaultProfile, err := filepath.EvalSymlinks(filepath.Join(home, ".codex"))
	if err == nil && profile == defaultProfile {
		return "", errors.New("the managed Codex profile must be separate from the default Codex profile")
	}
	return profile, nil
}

func (m managedCodex) instance() string {
	id := sha256.Sum256([]byte(m.Profile))
	return fmt.Sprintf("local-managed-codex-%x", id[:12])
}

func (m managedCodex) config(j job) (runtime.Config, error) {
	checkout, err := filepath.EvalSymlinks(j.Worker.Path)
	if err != nil {
		return runtime.Config{}, err
	}
	var coding *codexCodingBinding
	var resumeThread string
	if j.Worker.CodingSource != nil {
		coding, err = verifyCodexCodingWorktree(j.Worker, checkout)
		if err != nil {
			return runtime.Config{}, err
		}
		if j.ProviderBinding != "" {
			fingerprint, err := providerBindingFingerprintWithCoding(j, coding)
			if err != nil || fingerprint != j.ProviderBinding {
				return runtime.Config{}, errors.New("the managed Codex coding provider binding changed")
			}
		}
		if j.Worker.Reattach != nil {
			resumeThread = j.Worker.Reattach.Ref.SessionID
		}
	}
	servers, instructions, allowed := agentPolicy(j)
	if coding != nil {
		instructions += " Run the requested local tests in the assigned worktree. Keep test output and scratch files inside that worktree, and report outcomes through commander_result."
	}
	var toolNames []string
	for _, tool := range strings.Split(allowed, ",") {
		if name, ok := strings.CutPrefix(tool, "mcp__commander__"); ok {
			toolNames = append(toolNames, name)
		}
	}
	bridge := codexBridgeConfig{
		Executable: m.Executable, Profile: m.Profile,
		Policy: codexPolicy{Checkout: checkout, Server: servers["commander"], Tools: toolNames, Instructions: instructions,
			Coding: coding, ResumeThread: resumeThread, Model: j.localDefaultModel()},
	}
	if err := bridge.validate(); err != nil {
		return runtime.Config{}, err
	}
	config := runtime.Config{
		HarnessInstance: m.instance(), WorkingDirectory: j.Worker.Path, Command: "/usr/bin/env",
		Args:                []string{"-u", "CODEX_CONFIG", "-u", "DEFAULT_AUTH_REQUEST", "-u", "MODEL_PROVIDER", j.Adapter},
		OncePermissionsOnly: true,
		Env: map[string]string{
			codexBridgeEnv: string(rpcValue(bridge)), "CODEX_PATH": j.Executable, "CODEX_HOME": m.Profile,
			"NO_BROWSER": "1",
		},
	}
	return config, nil
}

type codexCodingBinding struct {
	Checkout, GitFile, GitDir, CommonDir providerFileIdentity
	Base, Branch                         string
}

func (b codexCodingBinding) matchesCheckout(ctx context.Context, checkout string) bool {
	current, err := readCodexCodingBinding(checkout)
	current.Base, current.Branch = b.Base, b.Branch
	if err != nil || current != b {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	head, err := worktrees.Source(ctx, checkout)
	assignment := worktrees.Checkout{Path: checkout, Branch: b.Branch, Base: b.Base}
	return err == nil && worktrees.VerifyRevision(ctx, assignment, head.Base) == nil
}

func verifyCodexCodingWorktree(w service.LaunchSpec, checkout string) (*codexCodingBinding, error) {
	refused := errors.New("managed Codex coding requires the worker's assigned local linked worktree")
	if w.Role != "worker" || w.Host != "localhost" || !filepath.IsAbs(w.Worktree) || !validID.MatchString(w.ID) {
		return nil, refused
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(w.Worktree))
	if err != nil || filepath.Join(parent, filepath.Base(w.Worktree)) != checkout {
		return nil, refused
	}
	binding, err := readCodexCodingBinding(checkout)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", refused, err)
	}
	assignment := worktrees.Checkout{Path: checkout, Branch: "commander/" + w.ID, Base: w.CodingSource.Base}
	binding.Base, binding.Branch = assignment.Base, assignment.Branch
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	revision := assignment.Base
	recordedAssignment := w.CodingSource.Path == w.Worktree
	if w.Reattach != nil && (!recordedAssignment || w.Reattach.Ref.SessionID == "") {
		return nil, refused
	}
	if recordedAssignment {
		if w.CodingSource.Branch != assignment.Branch {
			return nil, refused
		}
		current, err := worktrees.Source(ctx, checkout)
		if err != nil {
			return nil, refused
		}
		revision = current.Base
	} else {
		sourceRoot, err := filepath.EvalSymlinks(w.CodingSource.Path)
		if err != nil || sourceRoot == checkout {
			return nil, refused
		}
		if sourceGitDir, err := filepath.EvalSymlinks(filepath.Join(sourceRoot, ".git")); err != nil || sourceGitDir != binding.CommonDir.Path {
			source, err := readCodexCodingBinding(sourceRoot)
			if err != nil || source.CommonDir != binding.CommonDir {
				return nil, refused
			}
		}
	}
	if err := worktrees.VerifyRevision(ctx, assignment, revision); err != nil {
		return nil, fmt.Errorf("%w: %v", refused, err)
	}
	return &binding, nil
}

func readCodexCodingBinding(checkout string) (codexCodingBinding, error) {
	root, err := providerIdentity(checkout)
	if err != nil || root.Path != checkout {
		return codexCodingBinding{}, errors.New("invalid canonical linked Git checkout")
	}
	gitFile := filepath.Join(checkout, ".git")
	gitDir, err := resolveCodexGitLink(gitFile, "gitdir: ")
	if err != nil {
		return codexCodingBinding{}, err
	}
	backlink, err := resolveCodexGitLink(filepath.Join(gitDir, "gitdir"), "")
	if err != nil || backlink != gitFile {
		return codexCodingBinding{}, errors.New("linked Git metadata points to a different worktree")
	}
	commonDir, err := resolveCodexGitLink(filepath.Join(gitDir, "commondir"), "")
	if err != nil || filepath.Dir(gitDir) != filepath.Join(commonDir, "worktrees") {
		return codexCodingBinding{}, errors.New("linked Git metadata is outside the common worktree directory")
	}
	file, err := providerIdentity(gitFile)
	if err != nil {
		return codexCodingBinding{}, err
	}
	metadata, err := providerIdentity(gitDir)
	if err != nil {
		return codexCodingBinding{}, err
	}
	common, err := providerIdentity(commonDir)
	if err != nil {
		return codexCodingBinding{}, err
	}
	return codexCodingBinding{Checkout: root, GitFile: file, GitDir: metadata, CommonDir: common}, nil
}

func resolveCodexGitLink(file, prefix string) (string, error) {
	info, err := os.Lstat(file)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 4096 {
		return "", errors.New("invalid linked Git metadata file")
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return "", err
	}
	path, ok := strings.CutPrefix(strings.TrimRight(string(data), "\r\n"), prefix)
	if !ok || path == "" || strings.ContainsAny(path, "\x00\r\n") {
		return "", errors.New("invalid linked Git metadata path")
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(filepath.Dir(file), path)
	}
	return filepath.EvalSymlinks(path)
}
