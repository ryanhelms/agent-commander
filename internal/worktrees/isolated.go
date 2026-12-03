package worktrees

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var objectIDPattern = regexp.MustCompile(`^(?:[0-9a-f]{40}|[0-9a-f]{64})$`)

// PrepareStandalone copies the objects reachable from source.Base into a new,
// independent checkout. The caller must first authorize the entire reachable
// history, choose a trusted destination parent outside the source checkout,
// and enforce the worker's process and network isolation. This function is
// neither an authorization check nor a way to import worker commits back.
// Uncommitted changes, remotes, other refs, hooks and source configuration are
// not copied. Shallow, promisor, grafted and alternate-object repositories
// are refused. The caller must prevent concurrent mutation of the source and
// trusted destination parent while preparation is in progress.
func PrepareStandalone(ctx context.Context, source Checkout, destination, workerID string) (Checkout, error) {
	if !idPattern.MatchString(workerID) || !objectIDPattern.MatchString(source.Base) || !filepath.IsAbs(source.Path) || !filepath.IsAbs(destination) || filepath.Clean(destination) != destination {
		return Checkout{}, errors.New("standalone checkout requires an absolute source and destination, worker ID, and recorded commit ID")
	}
	sourcePath, err := filepath.EvalSymlinks(source.Path)
	if err != nil {
		return Checkout{}, err
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(destination))
	if err != nil {
		return Checkout{}, err
	}
	destination = filepath.Join(parent, filepath.Base(destination))
	if withinDirectory(sourcePath, destination) || withinDirectory(destination, sourcePath) {
		return Checkout{}, errors.New("standalone checkout must be outside the source checkout")
	}
	run := func(cwd string, stdin *os.File, stdout *os.File, args ...string) (string, error) {
		return isolatedGit(ctx, cwd, stdin, stdout, args...)
	}
	root, err := run(sourcePath, nil, nil, "rev-parse", "--show-toplevel")
	if err != nil {
		return Checkout{}, err
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil || withinDirectory(root, destination) || withinDirectory(destination, root) {
		return Checkout{}, errors.New("standalone checkout must be outside the source repository")
	}
	common, err := run(sourcePath, nil, nil, "rev-parse", "--git-common-dir")
	if err != nil {
		return Checkout{}, err
	}
	if !filepath.IsAbs(common) {
		common = filepath.Join(sourcePath, common)
	}
	common, err = filepath.EvalSymlinks(common)
	if err != nil || withinDirectory(common, destination) || withinDirectory(destination, common) {
		return Checkout{}, errors.New("standalone checkout must be outside the source Git directory")
	}
	if err := os.Mkdir(destination, 0700); err != nil {
		return Checkout{}, err
	}
	keep := false
	defer func() {
		if !keep {
			_ = os.RemoveAll(destination)
		}
	}()
	if err := rejectPromisor(ctx, sourcePath); err != nil {
		return Checkout{}, err
	}
	base, err := run(sourcePath, nil, nil, "rev-parse", "--verify", "--end-of-options", source.Base+"^{commit}")
	if err != nil || base != source.Base {
		return Checkout{}, errors.New("standalone checkout requires an existing recorded commit ID")
	}
	shallow, err := run(sourcePath, nil, nil, "rev-parse", "--is-shallow-repository")
	if err != nil || shallow != "false" {
		return Checkout{}, errors.New("shallow or unavailable repository cannot be prepared")
	}
	format, err := run(sourcePath, nil, nil, "rev-parse", "--show-object-format")
	if err != nil || (format != "sha1" && format != "sha256") || (format == "sha1" && len(base) != 40) || (format == "sha256" && len(base) != 64) {
		return Checkout{}, errors.New("unsupported repository object format")
	}
	if err := rejectAlternatesAndGrafts(ctx, sourcePath); err != nil {
		return Checkout{}, err
	}
	if _, err := run(destination, nil, nil, "init", "--quiet", "--template=", "--object-format="+format); err != nil {
		return Checkout{}, err
	}
	pack, err := os.CreateTemp(destination, ".commander-pack-")
	if err != nil {
		return Checkout{}, err
	}
	packPath := pack.Name()
	defer os.Remove(packPath)
	defer pack.Close()
	input, err := os.CreateTemp(destination, ".commander-revisions-")
	if err != nil {
		return Checkout{}, err
	}
	inputPath := input.Name()
	defer os.Remove(inputPath)
	defer input.Close()
	if _, err = input.WriteString(base + "\n"); err != nil {
		return Checkout{}, err
	}
	if _, err = input.Seek(0, 0); err != nil {
		return Checkout{}, err
	}
	if _, err = run(sourcePath, input, pack, "pack-objects", "--stdout", "--revs", "--no-reuse-delta", "--no-reuse-object"); err != nil {
		return Checkout{}, err
	}
	if _, err = pack.Seek(0, 0); err != nil {
		return Checkout{}, err
	}
	if _, err = run(destination, pack, nil, "index-pack", "--stdin", "--fix-thin"); err != nil {
		return Checkout{}, err
	}
	for _, file := range []*os.File{pack, input} {
		if err := file.Close(); err != nil {
			return Checkout{}, err
		}
		if err := os.Remove(file.Name()); err != nil {
			return Checkout{}, err
		}
	}
	branch := "commander/" + workerID
	if _, err = run(destination, nil, nil, "switch", "--quiet", "--create", branch, base); err != nil {
		return Checkout{}, err
	}
	if _, err = run(destination, nil, nil, "fsck", "--connectivity-only", "--no-reflogs"); err != nil {
		return Checkout{}, err
	}
	keep = true
	return Checkout{Path: destination, Branch: branch, Base: base}, nil
}

// Promisor configuration can cause object reads to fetch missing objects.
func rejectPromisor(ctx context.Context, path string) error {
	for _, key := range []string{`^extensions\.partialclone$`, `^remote\..*\.promisor$`} {
		cmd := exec.CommandContext(ctx, "git", "-C", path, "config", "--includes", "--get-regexp", key)
		cmd.Env = isolatedGitEnvironment()
		err := cmd.Run()
		if err == nil {
			return errors.New("promisor repositories are not supported")
		}
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 1 {
			return errors.New("cannot inspect repository configuration")
		}
	}
	return nil
}

func rejectAlternatesAndGrafts(ctx context.Context, path string) error {
	for _, entry := range []string{"objects/info/alternates", "info/grafts"} {
		gitPath, err := isolatedGit(ctx, path, nil, nil, "rev-parse", "--git-path", entry)
		if err != nil {
			return err
		}
		if !filepath.IsAbs(gitPath) {
			gitPath = filepath.Join(path, gitPath)
		}
		if _, err := os.Lstat(gitPath); err == nil || !errors.Is(err, os.ErrNotExist) {
			return errors.New("alternate object directories and grafts are not supported")
		}
	}
	return nil
}

func isolatedGit(ctx context.Context, cwd string, stdin *os.File, stdout *os.File, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", cwd, "-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false"}, args...)...)
	// A descendant may retain an output pipe after Git exits or is canceled.
	// Bound the drain; this does not terminate that descendant or its effects.
	cmd.WaitDelay = 250 * time.Millisecond
	cmd.Env = isolatedGitEnvironment()
	if stdin != nil {
		cmd.Stdin = stdin
	}
	var output, diagnostics boundedGitOutput
	cmd.Stderr = &diagnostics
	if stdout == nil {
		cmd.Stdout = &output
	} else {
		cmd.Stdout = stdout
	}
	runErr := cmd.Run()
	if err := errors.Join(runErr, bundleContextError(ctx)); err != nil {
		// Git configuration and filters may emit arbitrary data on stderr. Do not
		// expose those diagnostics to a caller or result recipient.
		return "", fmt.Errorf("isolated git %s failed: %w", args[0], err)
	}
	if output.truncated || diagnostics.truncated {
		return "", errors.New("git output exceeded the preparation limit")
	}
	return strings.TrimSpace(string(output.data)), nil
}

// Git and any child filters receive only this fixed environment. The Git
// executable is still resolved using the parent PATH before this environment
// is applied; trusted executable selection and isolation remain prerequisites.
func isolatedGitEnvironment() []string {
	return []string{
		"PATH=/usr/bin:/bin", "HOME=/dev/null", "XDG_CONFIG_HOME=/dev/null", "LC_ALL=C",
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0",
		"GIT_NO_REPLACE_OBJECTS=1", "GIT_NO_LAZY_FETCH=1", "GIT_OPTIONAL_LOCKS=0",
	}
}

type boundedGitOutput struct {
	data      []byte
	truncated bool
}

func (out *boundedGitOutput) Write(data []byte) (int, error) {
	const maximum = 64 << 10
	room := maximum - len(out.data)
	if len(data) > room {
		out.truncated = true
	}
	out.data = append(out.data, data[:min(room, len(data))]...)
	return len(data), nil
}

func withinDirectory(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
