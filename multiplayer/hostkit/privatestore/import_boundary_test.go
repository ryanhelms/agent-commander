package privatestore

import (
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// The shared private store is kernel infrastructure. This closed list keeps
// it independent of Commander, multiplayer features and other hostkit
// packages, including sources excluded by the current platform's build tags.
// New dependencies require an explicit architecture review.
var privateStoreImports = map[string]bool{
	"bytes": true, "context": true, "crypto/hmac": true, "crypto/rand": true,
	"crypto/sha256": true, "encoding/binary": true, "encoding/hex": true,
	"encoding/json": true, "errors": true, "fmt": true, "io": true,
	"math": true, "os": true, "path/filepath": true, "sort": true,
	"strings": true, "sync": true, "syscall": true, "unicode/utf8": true, "unsafe": true,
	"golang.org/x/sys/unix": true,
}

func checkPrivateStoreImports(name string, source []byte) error {
	file, err := parser.ParseFile(token.NewFileSet(), name, source, parser.ParseComments)
	if err != nil {
		return err
	}
	for _, entry := range file.Imports {
		path, err := strconv.Unquote(entry.Path.Value)
		if err != nil || !privateStoreImports[path] {
			return fmt.Errorf("%s: unsupported private-store dependency", name)
		}
	}
	for _, group := range file.Comments {
		for _, comment := range group.List {
			if strings.HasPrefix(comment.Text, "//go:linkname") {
				return fmt.Errorf("%s: go:linkname is not allowed in the private store", name)
			}
		}
	}
	return nil
}

func TestPrivateStoreImportBoundary(t *testing.T) {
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
		return checkPrivateStoreImports(path, raw)
	})
	if err != nil {
		t.Fatal(err)
	}
	if count == 0 {
		t.Fatal("private-store production files were not checked")
	}
}

func TestPrivateStoreImportBoundaryRejectsFeatureDependencies(t *testing.T) {
	for _, path := range []string{"agentcommander/internal/service", "agentcommander.network/pilot/internal/device", "agentcommander.network/hostkit/github", "example.com/feature"} {
		source := []byte("package fixture\nimport _ " + strconv.Quote(path) + "\n")
		if err := checkPrivateStoreImports("fixture.go", source); err == nil {
			t.Fatalf("allowed feature dependency %q", path)
		}
	}
	if err := checkPrivateStoreImports("fixture.go", []byte("package fixture\nimport \"unsafe\"\n//go:linkname x external.feature\nvar x int\n")); err == nil {
		t.Fatal("allowed go:linkname")
	}
	if err := checkPrivateStoreImports("fixture.go", []byte("package fixture\nimport (\"fmt\"; \"sort\"; \"unicode/utf8\"; \"golang.org/x/sys/unix\")\n")); err != nil {
		t.Fatalf("rejected approved dependencies: %v", err)
	}
}
