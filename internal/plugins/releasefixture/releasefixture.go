// Package releasefixture builds signed plugin releases and a fake gh for
// tests. Keys are generated per test and never written to the repository.
// Nothing here reaches the network.
package releasefixture

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Key is a throwaway publisher key.
type Key struct {
	Private ed25519.PrivateKey
	PEM     []byte
	// Fingerprint is "sha256:" and the hex SHA-256 of the key's DER bytes.
	Fingerprint string
}

// NewKey generates a publisher key.
func NewKey() Key {
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		panic(err)
	}
	der, err := x509.MarshalPKIXPublicKey(public)
	if err != nil {
		panic(err)
	}
	sum := sha256.Sum256(der)
	return Key{
		Private: private, PEM: pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}),
		Fingerprint: "sha256:" + hex.EncodeToString(sum[:]),
	}
}

// File is one archive entry. A Link entry is a symlink, a Hard entry a hard
// link; both name their target in Body.
type File struct {
	Name string
	Body string
	Mode int64
	Link bool
	Hard bool
	Dir  bool
}

// TarGz packs files into a .tar.gz archive.
func TarGz(files []File) []byte {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, f := range files {
		mode := f.Mode
		if mode == 0 {
			mode = 0o644
		}
		header := &tar.Header{Name: f.Name, Mode: mode, Size: int64(len(f.Body)), Typeflag: tar.TypeReg}
		switch {
		case f.Link:
			header.Typeflag, header.Linkname, header.Size = tar.TypeSymlink, f.Body, 0
		case f.Hard:
			header.Typeflag, header.Linkname, header.Size = tar.TypeLink, f.Body, 0
		case f.Dir:
			header.Typeflag, header.Size, header.Mode = tar.TypeDir, 0, 0o755
		}
		if err := tw.WriteHeader(header); err != nil {
			panic(err)
		}
		if header.Typeflag == tar.TypeReg {
			if _, err := tw.Write([]byte(f.Body)); err != nil {
				panic(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		panic(err)
	}
	if err := gz.Close(); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

// Zip packs files into a .zip archive.
func Zip(files []File) []byte {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range files {
		header := &zip.FileHeader{Name: f.Name, Method: zip.Deflate}
		mode := os.FileMode(f.Mode)
		if mode == 0 {
			mode = 0o644
		}
		switch {
		case f.Link:
			mode = os.ModeSymlink | 0o777
		case f.Dir:
			mode = os.ModeDir | 0o755
		}
		header.SetMode(mode)
		w, err := zw.CreateHeader(header)
		if err != nil {
			panic(err)
		}
		if !f.Dir {
			if _, err := w.Write([]byte(f.Body)); err != nil {
				panic(err)
			}
		}
	}
	if err := zw.Close(); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

// Statement mirrors plugin-release.json.
type Statement struct {
	Schema     int     `json:"schema"`
	Repository string  `json:"repository"`
	Tag        string  `json:"tag"`
	ID         string  `json:"id"`
	Version    string  `json:"version"`
	Assets     []Asset `json:"assets"`
}

// Asset is one archive in a statement.
type Asset struct {
	Platform string `json:"platform"`
	Name     string `json:"name"`
	SHA256   string `json:"sha256"`
	Size     int64  `json:"size"`
}

// Release is one fixture release before it is published.
type Release struct {
	Repository string
	Tag        string
	ID         string
	Version    string
	Key        Key
	// Archives maps a platform to the archive's file name and bytes.
	Archives map[string]Archive
	// Mutate may change the statement before it is signed.
	Mutate func(*Statement)
	// Tamper may change the published assets after signing, by name.
	Tamper func(map[string][]byte)
}

// Archive is one archive asset.
type Archive struct {
	Name  string
	Bytes []byte
}

// Publish writes a release under root as the fake gh serves it, and marks it
// the latest release of its repository.
func Publish(root string, r Release) {
	statement := Statement{Schema: 1, Repository: r.Repository, Tag: r.Tag, ID: r.ID, Version: r.Version}
	assets := map[string][]byte{}
	for _, platform := range slices.Sorted(maps.Keys(r.Archives)) {
		a := r.Archives[platform]
		sum := sha256.Sum256(a.Bytes)
		statement.Assets = append(statement.Assets, Asset{Platform: platform, Name: a.Name, SHA256: hex.EncodeToString(sum[:]), Size: int64(len(a.Bytes))})
		assets[a.Name] = a.Bytes
	}
	if r.Mutate != nil {
		r.Mutate(&statement)
	}
	raw, err := json.MarshalIndent(statement, "", "  ")
	if err != nil {
		panic(err)
	}
	assets["plugin-release.json"] = raw
	assets["plugin-release.json.sig"] = ed25519.Sign(r.Key.Private, raw)
	assets["publisher.pem"] = r.Key.PEM
	if r.Tamper != nil {
		r.Tamper(assets)
	}
	dir := filepath.Join(root, filepath.FromSlash(r.Repository), r.Tag)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		panic(err)
	}
	type listed struct {
		Name string `json:"name"`
		Size int64  `json:"size"`
	}
	view := struct {
		TagName string   `json:"tagName"`
		Assets  []listed `json:"assets"`
	}{TagName: r.Tag}
	for _, name := range slices.Sorted(maps.Keys(assets)) {
		view.Assets = append(view.Assets, listed{Name: name, Size: int64(len(assets[name]))})
		write(filepath.Join(dir, name), assets[name])
	}
	rawView, _ := json.Marshal(view)
	write(filepath.Join(dir, "view.json"), rawView)
	write(filepath.Join(root, filepath.FromSlash(r.Repository), "latest"), []byte(r.Tag))
}

func write(path string, body []byte) {
	if err := os.WriteFile(path, body, 0o600); err != nil {
		panic(err)
	}
}

// FakeGH writes a gh stand-in into dir that serves releases published under
// root and appends each call's arguments, separated by US characters, to
// root/argv.log. It accepts only the argument forms Commander uses.
func FakeGH(dir, root string) string {
	if strings.ContainsAny(root, "'\n") {
		panic("fixture root must not contain quotes")
	}
	script := fmt.Sprintf(`#!/bin/sh
root='%s'
{ for a in "$@"; do printf '%%s\037' "$a"; done; printf '\n'; } >> "$root/argv.log"
[ "$1" = release ] || { echo "unexpected command $1" >&2; exit 2; }
mode=$2; shift 2
repo=; pattern=; tag=; output=
while [ $# -gt 0 ]; do
  case "$1" in
    --repo) repo=$2; shift 2 ;;
    --pattern) pattern=$2; shift 2 ;;
    --json) [ "$2" = tagName,assets ] || exit 2; shift 2 ;;
    --output) output=$2; shift 2 ;;
    --) tag=$2; shift 2 ;;
    *) echo "unexpected argument $1" >&2; exit 2 ;;
  esac
done
[ -n "$tag" ] || tag=$(cat "$root/$repo/latest" 2>/dev/null)
dir="$root/$repo/$tag"
[ -n "$tag" ] && [ -d "$dir" ] || { echo "release not found" >&2; exit 1; }
case "$mode" in
  view) cat "$dir/view.json" ;;
  download)
    [ "$output" = - ] || { echo "expected --output -" >&2; exit 2; }
    [ -f "$dir/$pattern" ] || { echo "no assets match the file pattern" >&2; exit 1; }
    cat "$dir/$pattern" ;;
  *) exit 2 ;;
esac
`, root)
	path := filepath.Join(dir, "gh")
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		panic(err)
	}
	return path
}

// Calls reads the fake gh's argument log.
func Calls(root string) [][]string {
	raw, err := os.ReadFile(filepath.Join(root, "argv.log"))
	if err != nil {
		return nil
	}
	var calls [][]string
	for _, line := range strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n") {
		if line == "" {
			continue
		}
		calls = append(calls, strings.Split(strings.TrimSuffix(line, "\037"), "\037"))
	}
	return calls
}
