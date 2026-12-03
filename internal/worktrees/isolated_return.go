package worktrees

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
)

const maxStandaloneBundleBytes = 512 << 20

// ReceiveStandalone verifies a bundle against a server-recorded assignment,
// then imports its selected commit's objects without updating host refs, index,
// or checkout. The caller must authorize the assignment and result, verify the
// target repository identity, provide a private trusted scratch parent outside
// every checkout, and prevent concurrent changes to the target and scratch
// parent. It must also serialize pruning until the existing integration flow
// has pinned the commit: imported objects have no ref and can be pruned.
// A matching base alone does not prove which repository or actor sent a bundle.
// The context must have a deadline, and the caller must supply a conforming
// BundleSource and enforce CPU and storage quotas. The input-size limit does
// not bound expanded objects, traversal, generated packs or disk use.
// Any error, including cancellation, may occur after unreferenced objects have
// been written to the host; an error does not imply rollback.
func ReceiveStandalone(ctx context.Context, target, assignment Checkout, revision, scratchParent string, bundle BundleSource) (resultErr error) {
	if ctx == nil {
		return errors.New("bundle receipt requires a context with a deadline")
	}
	defer func() {
		if err := bundleContextError(ctx); err != nil {
			if resultErr != nil {
				resultErr = errors.Join(resultErr, err)
			} else {
				resultErr = err
			}
		}
	}()
	if _, ok := ctx.Deadline(); !ok {
		return errors.New("bundle receipt requires a context with a deadline")
	}
	if err := bundleContextError(ctx); err != nil {
		return err
	}
	worker, ok := strings.CutPrefix(assignment.Branch, "commander/")
	if !ok || !idPattern.MatchString(worker) || !objectIDPattern.MatchString(target.Base) || assignment.Base != target.Base || !objectIDPattern.MatchString(revision) || len(revision) != len(target.Base) || !filepath.IsAbs(target.Path) || !filepath.IsAbs(scratchParent) || nilBundleSource(bundle) {
		return errors.New("recorded target, assignment, revision, private scratch and bundle are required")
	}
	path, err := filepath.EvalSymlinks(target.Path)
	if err != nil {
		return err
	}
	scratchParent, err = filepath.EvalSymlinks(scratchParent)
	if err != nil {
		return err
	}
	run := func(cwd string, stdin, stdout *os.File, args ...string) (string, error) {
		return isolatedGit(ctx, cwd, stdin, stdout, args...)
	}
	root, err := run(path, nil, nil, "rev-parse", "--show-toplevel")
	if err != nil {
		return err
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil || withinDirectory(root, scratchParent) {
		return errors.New("scratch parent must be outside the target checkout")
	}
	common, err := run(path, nil, nil, "rev-parse", "--git-common-dir")
	if err != nil {
		return err
	}
	if !filepath.IsAbs(common) {
		common = filepath.Join(path, common)
	}
	common, err = filepath.EvalSymlinks(common)
	if err != nil || withinDirectory(common, scratchParent) {
		return errors.New("scratch parent must be outside the target Git directory")
	}
	if err := rejectPromisor(ctx, path); err != nil {
		return err
	}
	if err := rejectAlternatesAndGrafts(ctx, path); err != nil {
		return err
	}
	shallow, err := run(path, nil, nil, "rev-parse", "--is-shallow-repository")
	if err != nil || shallow != "false" {
		return errors.New("shallow or unavailable target repository is not supported")
	}
	base, err := run(path, nil, nil, "rev-parse", "--verify", "--end-of-options", target.Base+"^{commit}")
	if err != nil || base != target.Base {
		return errors.New("target does not contain the recorded base commit")
	}
	format, err := run(path, nil, nil, "rev-parse", "--show-object-format")
	if err != nil || (format == "sha1" && len(revision) != 40) || (format == "sha256" && len(revision) != 64) || (format != "sha1" && format != "sha256") {
		return errors.New("target object format does not match the assignment")
	}
	dir, err := os.MkdirTemp(scratchParent, ".commander-return-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	bundleFile, err := os.OpenFile(filepath.Join(dir, "worker.bundle"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	size, copyErr := io.Copy(bundleFile, io.LimitReader(contextBundleReader{ctx, bundle}, maxStandaloneBundleBytes+1))
	closeErr := bundleFile.Close()
	if err := bundleContextError(ctx); err != nil {
		return errors.Join(err, copyErr, closeErr)
	}
	if copyErr != nil {
		return copyErr
	}
	if closeErr != nil {
		return closeErr
	}
	if size > maxStandaloneBundleBytes {
		return errors.New("worker bundle exceeds the size limit")
	}
	bundlePath := filepath.Join(dir, "worker.bundle")
	if _, err := run(dir, nil, nil, "init", "--quiet", "--bare", "--template=", "--object-format="+format, "repository.git"); err != nil {
		return err
	}
	staging := filepath.Join(dir, "repository.git")
	heads, err := run(staging, nil, nil, "bundle", "list-heads", bundlePath)
	if err != nil {
		return err
	}
	fields := strings.Fields(heads)
	if len(fields) != 2 || fields[0] != revision || fields[1] != "refs/heads/"+assignment.Branch {
		return errors.New("bundle does not contain exactly the recorded worker branch and revision")
	}
	if _, err := run(staging, nil, nil, "-c", "transfer.fsckObjects=true", "fetch", "--no-tags", "--no-write-fetch-head", "--no-recurse-submodules", "--no-auto-maintenance", bundlePath, fields[1]); err != nil {
		return fmt.Errorf("read worker bundle: %w", err)
	}
	if _, err := run(staging, nil, nil, "fsck", "--strict", "--no-reflogs", revision); err != nil {
		return fmt.Errorf("verify worker objects: %w", err)
	}
	if _, err := run(staging, nil, nil, "merge-base", "--is-ancestor", base, revision); err != nil {
		return errors.New("worker revision does not descend from the recorded base")
	}
	// The revision can descend from base while a merge introduces a different
	// root or a branch forked before base. Compare the full set of commits new
	// relative to base to the subset that is descended from base. The counted
	// outputs are bounded independently of the number of commits; do not
	// truncate the traversal, since an omitted commit could be unauthorized.
	rangeSpec := base + ".." + revision
	all, err := run(staging, nil, nil, "rev-list", "--count", rangeSpec)
	if err != nil {
		return fmt.Errorf("inspect worker history: %w", err)
	}
	descendants, err := run(staging, nil, nil, "rev-list", "--count", "--ancestry-path="+base, rangeSpec)
	if err != nil {
		return fmt.Errorf("inspect worker ancestry: %w", err)
	}
	allCount, allErr := strconv.ParseUint(all, 10, 64)
	descendantCount, descendantErr := strconv.ParseUint(descendants, 10, 64)
	if allErr != nil || descendantErr != nil || allCount != descendantCount {
		return errors.New("worker history introduces commits outside the recorded base")
	}
	pack, err := os.CreateTemp(dir, "reachable-pack-")
	if err != nil {
		return err
	}
	defer pack.Close()
	input, err := os.CreateTemp(dir, "revision-")
	if err != nil {
		return err
	}
	defer input.Close()
	if _, err := input.WriteString(revision + "\n"); err != nil {
		return err
	}
	if _, err := input.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if _, err := run(staging, input, pack, "pack-objects", "--stdout", "--revs", "--no-reuse-delta", "--no-reuse-object"); err != nil {
		return err
	}
	if _, err := pack.Seek(0, io.SeekStart); err != nil {
		return err
	}
	return importVerifiedPack(ctx, func() error {
		_, err := run(path, pack, nil, "index-pack", "--stdin", "--strict")
		return err
	})
}

// Cancellation and an import error are both significant. Objects may already
// be present even when the import is canceled or returns an error.
func importVerifiedPack(ctx context.Context, importPack func() error) error {
	if err := bundleContextError(ctx); err != nil {
		return err
	}
	err := importPack()
	if err != nil {
		err = fmt.Errorf("import verified worker objects: %w", err)
	}
	if ctxErr := bundleContextError(ctx); ctxErr != nil {
		if err != nil {
			return errors.Join(ctxErr, err)
		}
		return ctxErr
	}
	return err
}

func nilBundleSource(source BundleSource) bool {
	if source == nil {
		return true
	}
	v := reflect.ValueOf(source)
	switch v.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return v.IsNil()
	default:
		return false
	}
}

// contextBundleReader prevents successful completion after cancellation and
// rejects broken readers instead of spinning or trusting invalid byte counts.
type contextBundleReader struct {
	ctx    context.Context
	source BundleSource
}

func (r contextBundleReader) Read(p []byte) (int, error) {
	if err := bundleContextError(r.ctx); err != nil {
		return 0, err
	}
	n, err := r.source.ReadContext(r.ctx, p)
	if ctxErr := bundleContextError(r.ctx); ctxErr != nil {
		return 0, errors.Join(ctxErr, err)
	}
	if n < 0 || n > len(p) {
		return 0, errors.New("bundle source returned an invalid byte count")
	}
	if n == 0 && err == nil && len(p) != 0 {
		return 0, io.ErrNoProgress
	}
	return n, err
}
