// Package gitinspect shares the hardened local Git inspection used by
// Commander repository integrations. Inspection does not authorize a caller
// or prove that an origin's mutable name is an immutable repository identity.
package gitinspect

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"agentcommander.network/hostkit/github"
)

var ErrInvalid = errors.New("invalid Git checkout")

// Checkout is a snapshot of local checkout metadata and its GitHub origin.
// Reinspect and reauthorize before a later mutation or launch.
type Checkout struct {
	Path, GitDir, CommonDir, Locator string
	files                            [5]os.FileInfo
}

// SameWorktree identifies the same currently inspected checkout even when the
// host filesystem accepts different path spellings. Two linked worktrees of
// the same repository are distinct. This comparison is local to one host and
// must be repeated when binding or using a checkout.
func (c Checkout) SameWorktree(other Checkout) bool {
	if c.Locator != other.Locator {
		return false
	}
	for _, i := range []int{0, 1, 2, 3} {
		if c.files[i] == nil || other.files[i] == nil || !os.SameFile(c.files[i], other.files[i]) {
			return false
		}
	}
	return true
}

// SameCheckout checks two inspections for matching origin and local
// filesystem objects. This is not a substitute for an OS isolation or
// mutation fence: a trusted caller must recheck at the point of use.
func (c Checkout) SameCheckout(other Checkout) bool {
	if c.Path != other.Path || c.GitDir != other.GitDir || c.CommonDir != other.CommonDir || c.Locator != other.Locator {
		return false
	}
	for i, before := range c.files {
		after := other.files[i]
		if before == nil || after == nil || !os.SameFile(before, after) || before.Mode() != after.Mode() {
			return false
		}
		if (i == 1 && before.Mode().IsRegular()) || i == 4 {
			if before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
				return false
			}
		}
	}
	return true
}

func (c *Checkout) capture() error {
	paths := []string{c.Path, filepath.Join(c.Path, ".git"), c.GitDir, c.CommonDir, filepath.Join(c.CommonDir, "config")}
	for i, path := range paths {
		info, err := os.Lstat(path)
		if err != nil {
			return ErrInvalid
		}
		c.files[i] = info
	}
	return nil
}

// Run executes Git with the restricted environment used by the multiplayer
// repository integration. The caller must still validate each command and
// its inputs; this helper does not establish repository authority.
func Run(ctx context.Context, dir string, env []string, body []byte, args ...string) (string, error) {
	limit, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	cmd := exec.CommandContext(limit, "/usr/bin/git", append([]string{"--no-replace-objects", "-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false", "-c", "gc.auto=0", "-c", "core.commitGraph=false", "-c", "credential.helper=", "-c", "protocol.allow=never", "-c", "http.followRedirects=false", "-c", "commit.gpgSign=false", "-c", "push.gpgSign=false"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append([]string{"PATH=/usr/bin:/bin", "HOME=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_NO_LAZY_FETCH=1", "GIT_NO_REPLACE_OBJECTS=1", "GIT_ATTR_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0", "GIT_LITERAL_PATHSPECS=1", "LC_ALL=C"}, env...)
	cmd.Stdin = bytes.NewReader(body)
	var out bytes.Buffer
	cmd.Stdout = &limitedOutput{dst: &out, remaining: 512 << 10}
	cmd.Stderr = io.Discard
	if err := cmd.Run(); err != nil {
		if limit.Err() != nil {
			return "", limit.Err()
		}
		return "", err
	}
	return strings.TrimSpace(out.String()), nil
}

type limitedOutput struct {
	dst       io.Writer
	remaining int
}

func (w *limitedOutput) Write(p []byte) (int, error) {
	if len(p) > w.remaining {
		return 0, errors.New("output limit exceeded")
	}
	w.remaining -= len(p)
	return w.dst.Write(p)
}

// SmallFile rejects nonregular or oversized Git metadata files.
func SmallFile(path string) (string, error) {
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() || st.Size() > 8192 {
		return "", ErrInvalid
	}
	file, err := os.Open(path)
	if err != nil {
		return "", ErrInvalid
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(st, opened) || opened.Size() > 8192 {
		return "", ErrInvalid
	}
	data, err := io.ReadAll(io.LimitReader(file, 8193))
	if err != nil || len(data) > 8192 {
		return "", ErrInvalid
	}
	after, err := os.Lstat(path)
	if err != nil || !os.SameFile(opened, after) || opened.Mode() != after.Mode() || opened.Size() != after.Size() || !opened.ModTime().Equal(after.ModTime()) {
		return "", ErrInvalid
	}
	return strings.TrimSpace(string(data)), nil
}

// BoundedGitPath rejects symlinks beneath refs and logs before Git traverses
// them. Missing descendants are allowed, as with the existing action code.
func BoundedGitPath(root, relative string) bool {
	p := root
	for _, part := range strings.Split(relative, "/") {
		p = filepath.Join(p, part)
		st, err := os.Lstat(p)
		if errors.Is(err, os.ErrNotExist) {
			return true
		}
		if err != nil || st.Mode()&os.ModeSymlink != 0 {
			return false
		}
	}
	return true
}

// LocatorParser validates one provider-specific origin and returns its
// credential-free repository locator. It must reject credentials, unsupported
// provider instances and ambiguous or malformed origins.
type LocatorParser func(string) (string, error)

// InspectGitHub requires a canonical checkout and one credential-free GitHub
// origin. It supports regular and linked worktrees with verified backlinks.
// It is a point-in-time inspection, not a pin on filesystem identity.
func InspectGitHub(ctx context.Context, path string) (Checkout, error) {
	return Inspect(ctx, path, github.ParseOrigin)
}

// Inspect applies the shared checkout and Git metadata checks to an origin
// parser selected by the service for a configured source-control provider.
// The parser and caller still own provider semantics and identity validation.
func Inspect(ctx context.Context, path string, parse LocatorParser) (Checkout, error) {
	var info Checkout
	if ctx == nil || parse == nil || !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return info, ErrInvalid
	}
	canonical, err := filepath.EvalSymlinks(path)
	if err != nil || canonical != path {
		return info, ErrInvalid
	}
	info.Path = canonical
	dot := filepath.Join(canonical, ".git")
	marker, err := os.Lstat(dot)
	if err != nil {
		return Checkout{}, ErrInvalid
	}
	if marker.IsDir() {
		info.GitDir, info.CommonDir = dot, dot
	} else {
		pointer, err := SmallFile(dot)
		if err != nil || !strings.HasPrefix(pointer, "gitdir: ") {
			return Checkout{}, ErrInvalid
		}
		gd := strings.TrimPrefix(pointer, "gitdir: ")
		if !filepath.IsAbs(gd) {
			gd = filepath.Join(canonical, gd)
		}
		gd, err = filepath.EvalSymlinks(gd)
		if err != nil {
			return Checkout{}, ErrInvalid
		}
		back, err := SmallFile(filepath.Join(gd, "gitdir"))
		if err != nil || back != dot {
			return Checkout{}, ErrInvalid
		}
		relative, err := SmallFile(filepath.Join(gd, "commondir"))
		if err != nil || relative != "../.." || filepath.Base(filepath.Dir(gd)) != "worktrees" {
			return Checkout{}, ErrInvalid
		}
		info.GitDir, info.CommonDir = gd, filepath.Dir(filepath.Dir(gd))
	}
	for _, name := range []string{"objects", "refs"} {
		dir := filepath.Join(info.CommonDir, name)
		resolved, err := filepath.EvalSymlinks(dir)
		if err != nil || resolved != dir {
			return Checkout{}, ErrInvalid
		}
	}
	if !BoundedGitPath(info.CommonDir, "config") || !BoundedGitPath(info.CommonDir, "packed-refs") || !BoundedGitPath(info.GitDir, "HEAD") {
		return Checkout{}, ErrInvalid
	}
	if err := info.capture(); err != nil {
		return Checkout{}, ErrInvalid
	}
	origin, err := Run(ctx, "/", nil, nil, "config", "--file", filepath.Join(info.CommonDir, "config"), "--no-includes", "--get-all", "remote.origin.url")
	if err != nil || strings.Contains(origin, "\n") {
		return Checkout{}, ErrInvalid
	}
	info.Locator, err = parse(origin)
	if err != nil || !validLocator(info.Locator) {
		return Checkout{}, ErrInvalid
	}
	last := info
	if err := last.capture(); err != nil || !info.SameCheckout(last) {
		return Checkout{}, ErrInvalid
	}
	return info, nil
}

func validLocator(locator string) bool {
	if !utf8.ValidString(locator) || len(locator) == 0 || len(locator) > 512 || strings.HasPrefix(locator, "/") || strings.ContainsAny(locator, "@:#?\\") || strings.ContainsFunc(locator, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return false
	}
	for _, segment := range strings.Split(locator, "/") {
		if segment == "" || segment == "." || segment == ".." {
			return false
		}
	}
	return true
}
