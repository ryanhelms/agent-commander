package argumentdigest

import (
	"fmt"
	goparser "go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Argument authentication is a kernel primitive. Its closed import list
// applies to all production source files, including other platform variants.
// New dependencies require explicit architecture review.
var argumentDigestImports = map[string]bool{
	"bytes": true, "crypto/hmac": true, "crypto/sha256": true,
	"encoding/binary": true, "encoding/json": true, "errors": true,
	"hash": true, "io": true, "sort": true, "strings": true,
	"unicode": true, "unicode/utf16": true, "unicode/utf8": true,
}

func checkArgumentDigestImports(name string, source []byte) error {
	file, err := goparser.ParseFile(token.NewFileSet(), name, source, goparser.ParseComments)
	if err != nil {
		return err
	}
	for _, entry := range file.Imports {
		path, err := strconv.Unquote(entry.Path.Value)
		if err != nil || !argumentDigestImports[path] {
			return fmt.Errorf("%s: unsupported argument-digest dependency", name)
		}
	}
	for _, group := range file.Comments {
		for _, comment := range group.List {
			if strings.HasPrefix(comment.Text, "//go:linkname") {
				return fmt.Errorf("%s: go:linkname is not allowed in argument digest", name)
			}
		}
	}
	return nil
}

func TestArgumentDigestImportBoundary(t *testing.T) {
	count := 0
	err := filepath.WalkDir(".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		count++
		return checkArgumentDigestImports(path, raw)
	})
	if err != nil {
		t.Fatal(err)
	}
	if count == 0 {
		t.Fatal("argument-digest production files were not checked")
	}
}

func TestArgumentDigestImportBoundaryRejectsFeatureDependencies(t *testing.T) {
	for _, path := range []string{"agentcommander/internal/service", "agentcommander.network/pilot/internal/device", "agentcommander.network/hostkit/github", "example.com/feature", "unsafe"} {
		source := []byte("package fixture\nimport _ " + strconv.Quote(path) + "\n")
		if err := checkArgumentDigestImports("fixture.go", source); err == nil {
			t.Fatalf("allowed dependency %q", path)
		}
	}
	if err := checkArgumentDigestImports("fixture.go", []byte("package fixture\n//go:linkname x external.feature\nvar x int\n")); err == nil {
		t.Fatal("allowed go:linkname")
	}
	if err := checkArgumentDigestImports("fixture.go", []byte("package fixture\nimport (\"bytes\"; \"crypto/hmac\")\n")); err != nil {
		t.Fatalf("rejected approved dependencies: %v", err)
	}
}
