package plugins

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

var (
	githubOwner = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})$`)
	githubRepo  = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,99}$`)
	// A tag never starts with "-", so gh can't read it as a flag.
	releaseTag = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,127}$`)
	// An asset name has no path separator and no glob character, so it is
	// safe as gh's --pattern and as a file name.
	assetName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,199}$`)
)

// ReleaseRef names a GitHub release: owner/repo, and a tag or "" for the
// latest release.
type ReleaseRef struct {
	Owner, Repo, Tag string
}

// ParseReleaseRef reads owner/repo or owner/repo@tag.
func ParseReleaseRef(s string) (ReleaseRef, error) {
	repository, tag, hasTag := strings.Cut(s, "@")
	owner, repo, ok := strings.Cut(repository, "/")
	ref := ReleaseRef{Owner: owner, Repo: repo, Tag: tag}
	if !ok || !githubOwner.MatchString(owner) || !githubRepo.MatchString(repo) || strings.HasSuffix(repo, ".git") {
		return ReleaseRef{}, fmt.Errorf("%q is not a GitHub repository; use owner/repo or owner/repo@tag", s)
	}
	if hasTag && !releaseTag.MatchString(tag) {
		return ReleaseRef{}, fmt.Errorf("release tag %q is invalid: use letters, digits, '.', '_', '+' and '-', starting with a letter or digit", tag)
	}
	return ref, nil
}

// Repository is owner/repo.
func (r ReleaseRef) Repository() string { return r.Owner + "/" + r.Repo }

func (r ReleaseRef) String() string {
	if r.Tag == "" {
		return r.Repository()
	}
	return r.Repository() + "@" + r.Tag
}

// GitHub reaches releases through the gh command line, so a private
// repository works with the person's own sign-in and Commander holds no
// GitHub token. gh always runs with an argument array, never a shell.
type GitHub struct {
	// Program is the gh executable; empty means gh on PATH.
	Program string
	// Timeout bounds each gh call; zero means two minutes.
	Timeout time.Duration
}

type githubRelease struct {
	TagName string        `json:"tagName"`
	Assets  []githubAsset `json:"assets"`
}

type githubAsset struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

const (
	maxGHOutput = 1 << 20
	maxGHStderr = 8 << 10
)

func (g GitHub) command(ctx context.Context, args ...string) (*exec.Cmd, context.CancelFunc, error) {
	program := g.Program
	if program == "" {
		path, err := exec.LookPath("gh")
		if err != nil {
			return nil, nil, errors.New("installing from a GitHub release needs the GitHub CLI (gh) on PATH; install it and run gh auth login")
		}
		program = path
	}
	timeout := g.Timeout
	if timeout <= 0 {
		timeout = 2 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Stdin = nil
	// gh reads its own sign-in from the environment and its config.
	cmd.Env = os.Environ()
	return cmd, cancel, nil
}

// run executes gh and copies at most limit bytes of its stdout to out.
func (g GitHub) run(ctx context.Context, out io.Writer, limit int64, args ...string) error {
	cmd, cancel, err := g.command(ctx, args...)
	if err != nil {
		return err
	}
	defer cancel()
	stderr := &limitedBuffer{limit: maxGHStderr}
	cmd.Stderr = stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("run gh: %w", err)
	}
	copied, copyErr := io.Copy(out, io.LimitReader(stdout, limit+1))
	if copied > limit {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return fmt.Errorf("gh %s returned more than %d bytes", args[1], limit)
	}
	_, _ = io.Copy(io.Discard, stdout)
	waitErr := cmd.Wait()
	if waitErr != nil {
		message := strings.TrimSpace(stderr.String())
		if message == "" {
			message = waitErr.Error()
		}
		return fmt.Errorf("gh release %s: %s", args[1], message)
	}
	return copyErr
}

// view reads a release's tag and assets; an empty tag reads the latest.
func (g GitHub) view(ctx context.Context, ref ReleaseRef) (githubRelease, error) {
	args := []string{"release", "view", "--repo", ref.Repository(), "--json", "tagName,assets"}
	if ref.Tag != "" {
		args = append(args, "--", ref.Tag)
	}
	var out bytes.Buffer
	if err := g.run(ctx, &out, maxGHOutput, args...); err != nil {
		return githubRelease{}, err
	}
	var release githubRelease
	if err := json.Unmarshal(out.Bytes(), &release); err != nil {
		return githubRelease{}, fmt.Errorf("read gh release view output: %w", err)
	}
	if !releaseTag.MatchString(release.TagName) || (ref.Tag != "" && release.TagName != ref.Tag) {
		return githubRelease{}, fmt.Errorf("gh returned release tag %q for %s", release.TagName, ref)
	}
	return release, nil
}

// download streams one asset of the exact tag to out, at most limit bytes.
func (g GitHub) download(ctx context.Context, repository, tag, asset string, limit int64, out io.Writer) error {
	if !assetName.MatchString(asset) || !releaseTag.MatchString(tag) {
		return fmt.Errorf("refusing to download asset %q of tag %q", asset, tag)
	}
	return g.run(ctx, out, limit, "release", "download", "--repo", repository, "--pattern", asset, "--output", "-", "--", tag)
}

type limitedBuffer struct {
	bytes.Buffer
	limit int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if room := b.limit - b.Len(); room > 0 {
		b.Buffer.Write(p[:min(room, len(p))])
	}
	return len(p), nil
}
