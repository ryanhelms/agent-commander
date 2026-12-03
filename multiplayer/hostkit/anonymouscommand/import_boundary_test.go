package anonymouscommand

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestProductionImportsRemainFeatureNeutral(t *testing.T) {
	allowed := map[string]bool{"bytes": true, "context": true, "errors": true, "io": true, "os": true, "os/exec": true, "runtime": true, "sync": true, "time": true}
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), filepath.Clean(name), nil, parser.ParseComments)
		if err != nil {
			t.Fatal(err)
		}
		count++
		for _, imp := range file.Imports {
			path, err := strconv.Unquote(imp.Path.Value)
			if err != nil || !allowed[path] {
				t.Fatalf("unsupported anonymous-command dependency: %q", imp.Path.Value)
			}
		}
		for _, group := range file.Comments {
			for _, comment := range group.List {
				if strings.HasPrefix(comment.Text, "//go:linkname") {
					t.Fatal("anonymous-command linkname is not allowed")
				}
			}
		}
	}
	if count == 0 {
		t.Fatal("no production files checked")
	}
}
