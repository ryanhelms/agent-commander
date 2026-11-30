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

// maxLayoutTemplate caps a declarative navigation template's file, and
// maxDeclarativeLayouts caps how many a manifest may hold, so a plugin's
// templates add at most 64 KiB to the contribution snapshot. A template is a
// few lines: one or two columns of at most five part names.
const (
	maxLayoutTemplate     = 4 << 10
	maxDeclarativeLayouts = 16
)

// checkAppearance checks the theme and layout contributions of the package at
// dir: each theme's token file must hold every role of the token set, and each
// declarative layout's template file must be an arrangement the host can draw.
func checkAppearance(m pluginapi.ManifestV2, dir string) error {
	if m.Contributes == nil {
		return nil
	}
	for _, theme := range m.Contributes.Themes {
		if err := checkThemeTokens(dir, theme); err != nil {
			return err
		}
	}
	declarative := 0
	for _, layout := range m.Contributes.Layouts {
		if layout.TemplateFile == "" {
			continue
		}
		if declarative++; declarative > maxDeclarativeLayouts {
			return fmt.Errorf("a plugin contributes at most %d layouts with a template_file", maxDeclarativeLayouts)
		}
		if err := checkLayoutTemplate(dir, layout); err != nil {
			return err
		}
	}
	return nil
}

// readLayoutTemplate reads a declarative layout's template file from the
// package at dir and returns it compacted. It checks only that the file is a
// JSON object of bounded size: install checks the arrangement, and the
// registry checks the entry again against layout.schema.json.
func readLayoutTemplate(dir string, layout pluginapi.Layout) (json.RawMessage, error) {
	raw, err := readLimited(filepath.Join(dir, filepath.FromSlash(layout.TemplateFile)), maxLayoutTemplate)
	if err != nil {
		return nil, layoutError(layout, err)
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, raw); err != nil {
		return nil, layoutError(layout, fmt.Errorf("the template file is not JSON: %w", err))
	}
	if compact.Len() == 0 || compact.Bytes()[0] != '{' {
		return nil, layoutError(layout, errors.New("the template file must be a JSON object"))
	}
	return compact.Bytes(), nil
}

// checkLayoutTemplate refuses a template file that does not match
// layout-arrangement.schema.json or breaks a rule the schema cannot state.
func checkLayoutTemplate(dir string, layout pluginapi.Layout) error {
	raw, err := readLayoutTemplate(dir, layout)
	if err != nil {
		return err
	}
	var document any
	if err := json.Unmarshal(raw, &document); err != nil {
		return layoutError(layout, fmt.Errorf("the template file is not JSON: %w", err))
	}
	schema, err := pluginapi.Schema("layout-arrangement")
	if err != nil {
		return layoutError(layout, err)
	}
	if err := schema.Validate(document); err != nil {
		return layoutError(layout, err)
	}
	var arrangement pluginapi.LayoutArrangement
	if err := json.Unmarshal(raw, &arrangement); err != nil {
		return layoutError(layout, err)
	}
	if err := checkArrangement(arrangement); err != nil {
		return layoutError(layout, err)
	}
	return nil
}

// checkArrangement applies the rules that keep every place reachable in an
// arrangement that already matches its schema. The app applies the same rules
// before it draws one (NavigationArrangement in LayoutArrangement.swift).
//
// The host draws Settings, every mode and Needs you itself, so no rule here
// asks a template to include them: an arrangement has no way to leave them out
// once it holds a way to every mode (the rail, or the list of every place).
func checkArrangement(a pluginapi.LayoutArrangement) error {
	const (
		rail       = pluginapi.LayoutArrangementColumnsPartsModeRail
		modeTitle  = pluginapi.LayoutArrangementColumnsPartsModeTitle
		modePlaces = pluginapi.LayoutArrangementColumnsPartsModePlaces
		allPlaces  = pluginapi.LayoutArrangementColumnsPartsAllPlaces
	)
	seen := map[pluginapi.LayoutArrangementColumnsParts]bool{}
	lists := 0
	for _, column := range a.Columns {
		for _, part := range column.Parts {
			if seen[part] {
				return fmt.Errorf("the template names %s twice; a part is drawn once", part)
			}
			seen[part] = true
		}
		switch {
		case !slices.Contains(column.Parts, rail):
			lists++
		case len(column.Parts) > 1:
			return fmt.Errorf("%s shares its column; give the rail a column of its own", rail)
		}
	}
	switch {
	case lists != 1:
		return fmt.Errorf("the template needs one list column beside the rail, and has %d", lists)
	case seen[modePlaces] == seen[allPlaces]:
		return fmt.Errorf("the list column needs one place list: %s or %s", modePlaces, allPlaces)
	case seen[modePlaces] && !seen[rail]:
		return fmt.Errorf("%s lists one mode, so the template needs %s to reach the others", modePlaces, rail)
	case seen[modeTitle] && !seen[rail]:
		return fmt.Errorf("%s names the rail's mode, so the template needs %s", modeTitle, rail)
	case a.FoldsGroups && !seen[allPlaces]:
		return fmt.Errorf("folds_groups folds the groups of %s, which the template leaves out", allPlaces)
	}
	return nil
}

func layoutError(layout pluginapi.Layout, err error) error {
	return fmt.Errorf("layout %q (%s): %w", layout.ID, layout.TemplateFile, err)
}

// withLayoutTemplates returns the layouts entries with each declarative
// template's contents in arrangement, read from the installed package at dir.
// An entry that names a host template is returned as it is.
func withLayoutTemplates(dir string, layouts []pluginapi.Layout, entries []json.RawMessage) ([]json.RawMessage, error) {
	if len(layouts) != len(entries) {
		return nil, errors.New("layouts entries do not match the manifest")
	}
	out := make([]json.RawMessage, 0, len(entries))
	for i, entry := range entries {
		if layouts[i].TemplateFile == "" {
			out = append(out, entry)
			continue
		}
		arrangement, err := readLayoutTemplate(dir, layouts[i])
		if err != nil {
			return nil, err
		}
		var members map[string]json.RawMessage
		if err := json.Unmarshal(entry, &members); err != nil {
			return nil, err
		}
		members["arrangement"] = arrangement
		filled, err := json.Marshal(members)
		if err != nil {
			return nil, err
		}
		out = append(out, filled)
	}
	return out, nil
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
