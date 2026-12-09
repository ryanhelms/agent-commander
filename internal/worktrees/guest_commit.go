package worktrees

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
)

// CommitStandalone commits selected guest files using the existing selective
// commit behavior and a bounded Git runner. It MUST run inside the verified
// isolated guest, never on the host against guest-writable Git configuration:
// repository configuration and attributes can execute guest code. The caller
// must establish the launch, assignment and policy independently, prevent
// concurrent checkout mutation, and enforce process, CPU, disk and network
// limits. Guest-local Git config supplies commit identity; no credentials or
// authorization are supplied by this function. An error or cancellation can
// follow a Git side effect and does not imply rollback or safe retry.
func CommitStandalone(ctx context.Context, assignment Checkout, message string, files []string) (revision string, resultErr error) {
	if ctx == nil {
		return "", errors.New("guest commit requires a context with a deadline")
	}
	defer func() { resultErr = errors.Join(resultErr, bundleContextError(ctx)) }()
	if _, ok := ctx.Deadline(); !ok {
		return "", errors.New("guest commit requires a context with a deadline")
	}
	if err := bundleContextError(ctx); err != nil {
		return "", err
	}
	worker, ok := strings.CutPrefix(assignment.Branch, "commander/")
	if !ok || !idPattern.MatchString(worker) || !objectIDPattern.MatchString(assignment.Base) || !filepath.IsAbs(assignment.Path) {
		return "", errors.New("recorded guest checkout, branch and base are required")
	}
	checkout, err := filepath.EvalSymlinks(assignment.Path)
	if err != nil {
		return "", err
	}
	run := func(ctx context.Context, cwd string, args ...string) (string, error) {
		return isolatedGit(ctx, cwd, nil, nil, args...)
	}
	current, err := sourceWithRunner(ctx, checkout, run)
	if err != nil {
		return "", err
	}
	root, err := filepath.EvalSymlinks(current.Path)
	if err != nil || root != checkout || current.Branch != assignment.Branch || !objectIDPattern.MatchString(current.Base) || len(current.Base) != len(assignment.Base) {
		return "", errors.New("guest checkout does not match the recorded assignment")
	}
	assignment.Path = checkout
	return commitWithRunner(ctx, assignment, message, files, run)
}
