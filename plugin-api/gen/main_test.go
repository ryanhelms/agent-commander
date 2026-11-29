package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// This is the drift check: it runs in `make test` and in CI's `go test ./...`.
func TestGeneratedTypesAreCurrent(t *testing.T) {
	files, err := generate("../..")
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range files {
		got, err := os.ReadFile(filepath.Join("../..", path))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s does not match the schemas; run `make generate` and commit it", path)
		}
	}
}

func TestChangedSchemaChangesOutput(t *testing.T) {
	copyOfRepository := t.TempDir()
	if err := os.CopyFS(filepath.Join(copyOfRepository, "plugin-api"), os.DirFS("..")); err != nil {
		t.Fatal(err)
	}
	before, err := generate(copyOfRepository)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(copyOfRepository, "plugin-api", "tool.schema.json")
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	changed := bytes.Replace(raw, []byte(`"mcp_tool": {`), []byte(`"extra_field": {"type": "string"}, "mcp_tool": {`), 1)
	if bytes.Equal(changed, raw) {
		t.Fatal("tool.schema.json has no mcp_tool property to change")
	}
	if err := os.WriteFile(file, changed, 0o644); err != nil {
		t.Fatal(err)
	}
	after, err := generate(copyOfRepository)
	if err != nil {
		t.Fatal(err)
	}
	for path := range before {
		if bytes.Equal(before[path], after[path]) {
			t.Errorf("%s did not change with the schema", path)
		}
	}
}
