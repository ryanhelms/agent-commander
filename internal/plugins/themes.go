package plugins

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"

	pluginapi "agentcommander/plugin-api"
)

// maxThemeFile caps a theme's token file. The design token files are about
// 5 KiB, and the manifest allows 16 themes, so a plugin adds at most 512 KiB
// to the contribution snapshot.
const maxThemeFile = 32 << 10

// checkAppearance checks the theme and layout contributions of the package at
// dir: each theme's token file must hold every role of the token set.
func checkAppearance(m pluginapi.ManifestV2, dir string) error {
	if m.Contributes == nil {
		return nil
	}
	for _, theme := range m.Contributes.Themes {
		if err := checkThemeTokens(dir, theme); err != nil {
			return err
		}
	}
	for _, layout := range m.Contributes.Layouts {
		if layout.TemplateFile != "" {
			return fmt.Errorf("layout %q: declarative templates (template_file) are not supported yet; choose a host template", layout.ID)
		}
	}
	return nil
}

// readThemeTokens reads a theme's token file from the package at dir and
// returns it compacted. It checks only that the file is a JSON object of
// bounded size: install checks the roles, and the registry checks the entry
// again against theme.schema.json.
func readThemeTokens(dir string, theme pluginapi.Theme) (json.RawMessage, error) {
	raw, err := readLimited(filepath.Join(dir, filepath.FromSlash(theme.File)), maxThemeFile)
	if err != nil {
		return nil, themeError(theme, err)
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, raw); err != nil {
		return nil, themeError(theme, fmt.Errorf("the token file is not JSON: %w", err))
	}
	if compact.Len() == 0 || compact.Bytes()[0] != '{' {
		return nil, themeError(theme, errors.New("the token file must be a JSON object"))
	}
	return compact.Bytes(), nil
}

// checkThemeTokens refuses a token file that misses a role, naming each one,
// or that otherwise does not match theme-tokens.schema.json.
func checkThemeTokens(dir string, theme pluginapi.Theme) error {
	tokens, err := readThemeTokens(dir, theme)
	if err != nil {
		return err
	}
	var document any
	if err := json.Unmarshal(tokens, &document); err != nil {
		return themeError(theme, fmt.Errorf("the token file is not JSON: %w", err))
	}
	schema, err := pluginapi.Schema("theme-tokens")
	if err != nil {
		return themeError(theme, err)
	}
	if missing := missingRoles(schema.Schema(), document); len(missing) > 0 {
		noun := "role"
		if len(missing) > 1 {
			noun = "roles"
		}
		return themeError(theme, fmt.Errorf("the theme is missing the %s %s", noun, strings.Join(missing, ", ")))
	}
	if err := schema.Validate(document); err != nil {
		return themeError(theme, err)
	}
	return nil
}

func themeError(theme pluginapi.Theme, err error) error {
	return fmt.Errorf("theme %q (%s): %w", theme.ID, theme.File, err)
}

// missingRoles lists, as dotted paths, the required token roles the document
// leaves out, following the schema's properties and its local $defs.
func missingRoles(root *jsonschema.Schema, document any) []string {
	var walk func(s *jsonschema.Schema, value any, path string) []string
	walk = func(s *jsonschema.Schema, value any, path string) []string {
		for depth := 0; s != nil && s.Ref != "" && depth < 8; depth++ {
			name, local := strings.CutPrefix(s.Ref, "#/$defs/")
			if !local {
				return nil
			}
			s = root.Defs[name]
		}
		object, ok := value.(map[string]any)
		if s == nil || !ok {
			return nil
		}
		var missing []string
		for _, key := range s.Required {
			if _, held := object[key]; !held {
				missing = append(missing, path+key)
			}
		}
		for key, child := range s.Properties {
			if v, held := object[key]; held {
				missing = append(missing, walk(child, v, path+key+".")...)
			}
		}
		return missing
	}
	missing := walk(root, document, "")
	slices.Sort(missing)
	return missing
}

// withThemeTokens returns the themes entries with each token file's contents
// in tokens, read from the installed package at dir. A file that no longer
// matches the token set, such as after a role is added, fails only its own
// entry: the registry holds it back and keeps the plugin's other entries.
func withThemeTokens(dir string, themes []pluginapi.Theme, entries []json.RawMessage) ([]json.RawMessage, error) {
	if len(themes) != len(entries) {
		return nil, errors.New("themes entries do not match the manifest")
	}
	out := make([]json.RawMessage, 0, len(entries))
	for i, entry := range entries {
		tokens, err := readThemeTokens(dir, themes[i])
		if err != nil {
			return nil, err
		}
		var members map[string]json.RawMessage
		if err := json.Unmarshal(entry, &members); err != nil {
			return nil, err
		}
		members["tokens"] = tokens
		filled, err := json.Marshal(members)
		if err != nil {
			return nil, err
		}
		out = append(out, filled)
	}
	return out, nil
}
