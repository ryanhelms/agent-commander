package plugins

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// unpackLimits bound what a release archive may unpack to. The ratio guards
// against a small archive that expands to fill the disk before the byte cap.
type unpackLimits struct {
	Bytes   int64
	Entries int
	Ratio   int64
}

var defaultUnpackLimits = unpackLimits{Bytes: maxPackageBytes, Entries: 10_000, Ratio: 200}

// unpackRelease unpacks a verified .tar.gz, .tgz or .zip archive into the
// empty directory dest. It refuses absolute paths, paths that leave dest,
// links of every kind, special files, duplicate files and archives over the
// limits. Files become owner-only and keep only the owner executable bit.
func unpackRelease(archive, name, dest string, limits unpackLimits) error {
	info, err := os.Stat(archive)
	if err != nil {
		return err
	}
	u := &unpacker{root: dest, limits: limits, remaining: limits.Bytes}
	if ratio := limits.Ratio * max(info.Size(), 1<<20); ratio < u.remaining {
		u.remaining = ratio
	}
	switch lower := strings.ToLower(name); {
	case strings.HasSuffix(lower, ".tar.gz"), strings.HasSuffix(lower, ".tgz"):
		err = u.tarGz(archive)
	case strings.HasSuffix(lower, ".zip"):
		err = u.zip(archive)
	default:
		err = errors.New("release archive must be .tar.gz, .tgz or .zip")
	}
	if err != nil {
		return fmt.Errorf("unpack %s: %w", name, err)
	}
	return nil
}

type unpacker struct {
	root      string
	limits    unpackLimits
	remaining int64
	entries   int
}

// target maps an archive name to a path inside root. "" means the root itself.
func (u *unpacker) target(name string) (string, error) {
	if name == "" || strings.ContainsAny(name, "\\\x00") || path.IsAbs(name) {
		return "", fmt.Errorf("unsafe path %q", name)
	}
	clean := path.Clean(name)
	if clean == ".." || strings.HasPrefix(clean, "../") {
		return "", fmt.Errorf("path %q leaves the package", name)
	}
	for _, part := range strings.Split(clean, "/") {
		if part == ".." {
			return "", fmt.Errorf("path %q leaves the package", name)
		}
	}
	if clean == "." {
		return "", nil
	}
	return filepath.Join(u.root, filepath.FromSlash(clean)), nil
}

func (u *unpacker) count() error {
	u.entries++
	if u.entries > u.limits.Entries {
		return fmt.Errorf("archive has more than %d entries", u.limits.Entries)
	}
	return nil
}

func (u *unpacker) dir(name string) error {
	target, err := u.target(name)
	if err != nil || target == "" {
		return err
	}
	return os.MkdirAll(target, 0o700)
}

// file writes one regular file of the declared size, counting the bytes it
// actually copies against the budget.
func (u *unpacker) file(name string, mode fs.FileMode, size int64, content io.Reader) error {
	target, err := u.target(name)
	if err != nil {
		return err
	}
	if target == "" {
		return fmt.Errorf("unsafe path %q", name)
	}
	if size < 0 || size > u.remaining {
		return errors.New("archive unpacks to more than its size limit")
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return err
	}
	perm := fs.FileMode(0o600)
	if mode.Perm()&0o100 != 0 {
		perm = 0o700
	}
	out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, perm)
	if err != nil {
		return fmt.Errorf("write %s: %w", name, err)
	}
	written, err := io.Copy(out, io.LimitReader(content, size+1))
	err = errors.Join(err, out.Close())
	if err != nil {
		return err
	}
	if written != size {
		return fmt.Errorf("%s does not match its declared size", name)
	}
	u.remaining -= written
	return nil
}

func (u *unpacker) tarGz(archive string) error {
	file, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer file.Close()
	gz, err := gzip.NewReader(file)
	if err != nil {
		return err
	}
	defer gz.Close()
	reader := tar.NewReader(gz)
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := u.count(); err != nil {
			return err
		}
		switch header.Typeflag {
		case tar.TypeDir:
			err = u.dir(header.Name)
		case tar.TypeReg:
			err = u.file(header.Name, header.FileInfo().Mode(), header.Size, reader)
		case tar.TypeXGlobalHeader:
		case tar.TypeSymlink, tar.TypeLink:
			err = fmt.Errorf("%s is a link; release archives may not contain links", header.Name)
		default:
			err = fmt.Errorf("%s is not a regular file or directory", header.Name)
		}
		if err != nil {
			return err
		}
	}
}

func (u *unpacker) zip(archive string) error {
	reader, err := zip.OpenReader(archive)
	if err != nil {
		return err
	}
	defer reader.Close()
	for _, entry := range reader.File {
		if err := u.count(); err != nil {
			return err
		}
		mode := entry.Mode()
		switch {
		case mode.IsDir():
			err = u.dir(entry.Name)
		case mode&fs.ModeSymlink != 0:
			err = fmt.Errorf("%s is a link; release archives may not contain links", entry.Name)
		case mode.IsRegular():
			if entry.UncompressedSize64 > uint64(u.remaining) {
				return errors.New("archive unpacks to more than its size limit")
			}
			var content io.ReadCloser
			if content, err = entry.Open(); err == nil {
				err = errors.Join(u.file(entry.Name, mode, int64(entry.UncompressedSize64), content), content.Close())
			}
		default:
			err = fmt.Errorf("%s is not a regular file or directory", entry.Name)
		}
		if err != nil {
			return err
		}
	}
	return nil
}
