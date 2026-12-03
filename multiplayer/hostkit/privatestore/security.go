//go:build darwin || linux

package privatestore

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// ErrRepositoryPlacement means security state would overlap a repository.
var ErrRepositoryPlacement = errors.New("security store overlaps a repository")

// ErrStoreBusy indicates another process holds the service instance store.
var ErrStoreBusy = errors.New("security store is already open")

// CheckoutRoots returns the current authoritative set of registered checkout
// roots. A failure must be reported rather than returning an incomplete set.
type CheckoutRoots func() ([]string, error)

// OpenSecurityStore opens this service instance's private, per-user directory.
// The ordinary service state directory selects a namespace only; it is never
// used as a location for security data. It must already exist; aliases resolve
// to one namespace. A process-lifetime exclusive lock serializes users of this
// API. No existing state is migrated or automatically recreated: callers must
// distinguish explicit enrollment from a missing or corrupt record and must
// inspect state after ErrWriteUncertain before retrying.
//
// The caller must provide current checkout roots and isolate worker processes
// from this directory separately. The local owner and other processes running
// as that user are trusted; this is not a boundary against a hostile same-UID
// process moving directories, changing mounts or changing the environment
// between checks. Detected mount transitions below the common ancestor are
// refused; this may reject disjoint checkouts on separate volumes. Some mount
// aliases may not be detected. Unknown checkouts remain outside the inventory
// guarantee.
func OpenSecurityStore(serviceStateDir string, roots CheckoutRoots) (*Directory, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	return openSecurityStore(home, serviceStateDir, roots)
}

func openSecurityStore(home, serviceStateDir string, roots CheckoutRoots) (*Directory, error) {
	if roots == nil {
		return nil, errors.New("checkout inventory is required")
	}
	if !filepath.IsAbs(home) || filepath.Clean(home) != home || !filepath.IsAbs(serviceStateDir) || filepath.Clean(serviceStateDir) != serviceStateDir {
		return nil, errors.New("home and service state paths must be absolute and clean")
	}
	canonicalState, err := filepath.EvalSymlinks(serviceStateDir)
	if err != nil {
		return nil, fmt.Errorf("resolve service state directory: %w", err)
	}
	stateInfo, err := os.Stat(canonicalState)
	if err != nil || !stateInfo.IsDir() {
		return nil, errors.New("service state directory is unavailable or not a directory")
	}
	canonicalState, err = canonicalDirectoryPath(canonicalState, stateInfo)
	if err != nil {
		return nil, fmt.Errorf("canonicalize service state directory: %w", err)
	}
	// Hash the configured instance path so a custom state directory cannot
	// redirect security files into a checkout or leak its path in the filename.
	digest := sha256.Sum256([]byte(canonicalState))
	return openProtectedDirectory(home, roots, ".agent-commander", "security", hex.EncodeToString(digest[:]))
}

func openProtectedDirectory(home string, roots CheckoutRoots, components ...string) (*Directory, error) {
	return openProtectedDirectoryMode(home, roots, true, components...)
}

func openProtectedDirectoryMode(home string, roots CheckoutRoots, create bool, components ...string) (*Directory, error) {
	if roots == nil || !filepath.IsAbs(home) || filepath.Clean(home) != home {
		return nil, errors.New("private directory requires an absolute home and checkout inventory")
	}
	path := home
	for _, component := range components {
		if !validName(component) {
			return nil, errors.New("invalid private directory component")
		}
		path = filepath.Join(path, component)
		if create {
			if err := ensurePrivateDirectory(path, syncDirectory); err != nil {
				return nil, err
			}
		} else {
			info, err := os.Lstat(path)
			if err != nil {
				return nil, err
			}
			if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
				return nil, errors.New("security store component is not a directory")
			}
		}
	}
	dir, err := OpenDirectory(path)
	if err != nil {
		return nil, err
	}
	dir.guard = func(d *Directory) error { return checkRepositoryPlacement(d, path, roots) }
	if err := dir.validate(); err != nil {
		dir.Close()
		return nil, err
	}
	flags := unix.O_RDWR | unix.O_NONBLOCK | unix.O_NOFOLLOW | unix.O_CLOEXEC
	if create {
		flags |= unix.O_CREAT
	}
	fd, err := unix.Openat(int(dir.dirs[len(dir.dirs)-1].Fd()), ".lock", flags, 0600)
	if err != nil {
		dir.Close()
		return nil, err
	}
	dir.lock = os.NewFile(uintptr(fd), ".lock")
	if err := validateFile(dir.lock); err != nil {
		dir.Close()
		return nil, err
	}
	if err := unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB); err != nil {
		dir.Close()
		if errors.Is(err, unix.EWOULDBLOCK) || errors.Is(err, unix.EAGAIN) {
			return nil, ErrStoreBusy
		}
		return nil, err
	}
	if err := dir.validate(); err != nil {
		dir.Close()
		return nil, err
	}
	return dir, nil
}

func ensurePrivateDirectory(path string, syncParent func(string) error) error {
	if err := os.Mkdir(path, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("security store component is not a directory")
	}
	// Re-sync even an existing entry: an interrupted first creation might not
	// have made its parent's directory entry durable.
	return syncParent(filepath.Dir(path))
}

func syncDirectory(path string) error {
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

func checkRepositoryPlacement(d *Directory, path string, roots CheckoutRoots) error {
	// Ordinary repositories, linked worktrees, bare repositories and linked
	// worktree Git directories all have one of these markers at an ancestor.
	// Treat an ambiguous marker as unsafe rather than parsing repository config.
	for _, ancestor := range d.dirs {
		fd := int(ancestor.Fd())
		git, err := entryExists(fd, ".git")
		if err != nil {
			return err
		}
		head, err := entryExists(fd, "HEAD")
		if err != nil {
			return err
		}
		objects, err := entryExists(fd, "objects")
		if err != nil {
			return err
		}
		common, err := entryExists(fd, "commondir")
		if err != nil {
			return err
		}
		if git || head && (objects || common) {
			return ErrRepositoryPlacement
		}
	}
	checkouts, err := roots()
	if err != nil {
		return fmt.Errorf("checkout inventory: %w", err)
	}
	for _, checkout := range checkouts {
		if !filepath.IsAbs(checkout) || filepath.Clean(checkout) != checkout {
			return errors.New("checkout root must be absolute and clean")
		}
		resolved, err := filepath.EvalSymlinks(checkout)
		if err != nil {
			return fmt.Errorf("resolve checkout root: %w", err)
		}
		metadata, err := checkoutGitDirectories(resolved)
		if err != nil {
			return fmt.Errorf("resolve checkout Git metadata: %w", err)
		}
		for _, candidate := range append([]string{resolved}, metadata...) {
			if err := rejectOverlap(d, path, candidate); err != nil {
				return err
			}
		}
	}
	return nil
}

func rejectOverlap(d *Directory, path, resolved string) error {
	if overlaps(path, resolved) {
		return ErrRepositoryPlacement
	}
	// Catch a checkout root reached by a different alias to an ancestor.
	info, err := os.Stat(resolved)
	if err != nil || !info.IsDir() {
		return errors.New("checkout root is unavailable or not a directory")
	}
	for _, ancestor := range d.dirs {
		ancestorInfo, err := ancestor.Stat()
		if err != nil {
			return err
		}
		if os.SameFile(ancestorInfo, info) {
			return ErrRepositoryPlacement
		}
	}
	// Also detect a registered checkout beneath the store when an alias
	// makes its lexical path differ from the held directory path.
	storeInfo, err := d.dirs[len(d.dirs)-1].Stat()
	if err != nil {
		return err
	}
	for current := resolved; ; current = filepath.Dir(current) {
		ancestorInfo, err := os.Stat(current)
		if err != nil {
			return fmt.Errorf("resolve checkout ancestor: %w", err)
		}
		if os.SameFile(storeInfo, ancestorInfo) {
			return ErrRepositoryPlacement
		}
		if filepath.Dir(current) == current {
			break
		}
	}
	checkoutPath, err := openTopologyPath(resolved)
	if err != nil {
		return err
	}
	defer closeTopologyPath(checkoutPath)
	return comparableMountTopology(d.dirs, checkoutPath)
}

// checkoutGitDirectories resolves a checkout's .git file/directory and its
// linked-worktree commondir. A common Git directory need not contain HEAD.
func checkoutGitDirectories(checkout string) ([]string, error) {
	gitPath := filepath.Join(checkout, ".git")
	if _, err := os.Lstat(gitPath); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	gitPath, err := filepath.EvalSymlinks(gitPath)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(gitPath)
	if err != nil {
		return nil, err
	}
	if info.Mode().IsRegular() {
		pointer, err := readGitPointer(gitPath)
		if err != nil {
			return nil, err
		}
		if !strings.HasPrefix(pointer, "gitdir: ") {
			return nil, errors.New("invalid Git directory pointer")
		}
		target := strings.TrimPrefix(pointer, "gitdir: ")
		if target == "" {
			return nil, errors.New("empty Git directory pointer")
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(checkout, target)
		}
		gitPath, err = filepath.EvalSymlinks(target)
		if err != nil {
			return nil, err
		}
	} else if !info.IsDir() {
		return nil, errors.New("invalid Git directory entry")
	}
	info, err = os.Stat(gitPath)
	if err != nil || !info.IsDir() {
		return nil, errors.New("Git directory unavailable")
	}
	result := []string{gitPath}
	commonPath := filepath.Join(gitPath, "commondir")
	if _, err := os.Lstat(commonPath); errors.Is(err, os.ErrNotExist) {
		return result, nil
	} else if err != nil {
		return nil, err
	}
	commonPath, err = filepath.EvalSymlinks(commonPath)
	if err != nil {
		return nil, err
	}
	common, err := readGitPointer(commonPath)
	if err != nil {
		return nil, err
	}
	if !filepath.IsAbs(common) {
		common = filepath.Join(gitPath, common)
	}
	common, err = filepath.EvalSymlinks(common)
	if err != nil {
		return nil, err
	}
	return append(result, common), nil
}

func readGitPointer(path string) (string, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return "", err
	}
	f := os.NewFile(uintptr(fd), path)
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return "", errors.New("Git pointer is not a regular file")
	}
	data, err := io.ReadAll(io.LimitReader(f, 4097))
	if err != nil || len(data) > 4096 {
		return "", errors.New("Git pointer unavailable or too long")
	}
	value := strings.TrimSuffix(strings.TrimSuffix(string(data), "\n"), "\r")
	if value == "" || strings.ContainsAny(value, "\r\n\x00") {
		return "", errors.New("invalid Git pointer")
	}
	return value, nil
}

func entryExists(fd int, name string) (bool, error) {
	var st unix.Stat_t
	err := unix.Fstatat(fd, name, &st, unix.AT_SYMLINK_NOFOLLOW)
	if errors.Is(err, unix.ENOENT) {
		return false, nil
	}
	return err == nil, err
}

func overlaps(a, b string) bool {
	within := func(parent, child string) bool {
		rel, err := filepath.Rel(parent, child)
		return err == nil && rel != ".." && !filepath.IsAbs(rel) && (len(rel) < 3 || rel[:3] != ".."+string(filepath.Separator))
	}
	return within(a, b) || within(b, a)
}
