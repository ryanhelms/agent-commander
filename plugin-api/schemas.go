// Package pluginapi is the plugin contract: its JSON Schemas and the types
// generated from them.
package pluginapi

import (
	"embed"
	"encoding/json"
	"fmt"
	"net/url"
	"path"
	"sync"

	"github.com/google/jsonschema-go/jsonschema"
)

//go:embed *.schema.json
var schemas embed.FS

var compiled sync.Map // name to func() (*jsonschema.Resolved, error)

// Schema returns the named contract schema, such as "manifest-v2", ready to
// validate. A $ref to another file resolves within the contract.
func Schema(name string) (*jsonschema.Resolved, error) {
	once, _ := compiled.LoadOrStore(name, sync.OnceValues(func() (*jsonschema.Resolved, error) {
		root, err := parseSchema(name + ".schema.json")
		if err != nil {
			return nil, err
		}
		return root.Resolve(&jsonschema.ResolveOptions{
			BaseURI: root.ID,
			Loader:  func(uri *url.URL) (*jsonschema.Schema, error) { return parseSchema(path.Base(uri.Path)) },
		})
	}))
	return once.(func() (*jsonschema.Resolved, error))()
}

// SchemaSource returns the named contract schema's file as written, such as
// the self-contained schema a system plugin declares for its extension point.
func SchemaSource(name string) ([]byte, error) { return schemas.ReadFile(name + ".schema.json") }

func parseSchema(file string) (*jsonschema.Schema, error) {
	raw, err := schemas.ReadFile(file)
	if err != nil {
		return nil, err
	}
	schema := new(jsonschema.Schema)
	if err := json.Unmarshal(raw, schema); err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	return schema, nil
}
