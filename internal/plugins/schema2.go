package plugins

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"agentcommander/internal/toolregistry"
	pluginapi "agentcommander/plugin-api"
)

// SupportedAPI is the contract major version this host speaks.
const SupportedAPI = "1"

// extensionPolicy applies host rules that cannot be expressed in the point's
// schema. Standalone plugin commands use the same policies as the service.
type extensionPolicy struct {
	point       string
	runsProgram bool
	check       func(owner string, entries []json.RawMessage) error
}

// ParseManifest decodes a manifest of either schema into the schema 2 form the
// host works with.
func ParseManifest(raw []byte) (pluginapi.ManifestV2, error) {
	var head struct {
		Schema int `json:"schema"`
	}
	if err := json.Unmarshal(raw, &head); err != nil {
		return pluginapi.ManifestV2{}, fmt.Errorf("invalid %s: %w", ManifestName, err)
	}
	if head.Schema == 2 {
		return parseSchema2(raw)
	}
	m, err := parseSchema1(raw)
	if err != nil {
		return pluginapi.ManifestV2{}, err
	}
	return m.adapt(), nil
}

// adapt is the Adapter that reads a schema 1 manifest as schema 2.
func (m Manifest) adapt() pluginapi.ManifestV2 {
	tools := make([]pluginapi.Tool, 0, len(m.Contributes.Tools))
	for _, t := range m.Contributes.Tools {
		tools = append(tools, pluginapi.Tool{
			ID: t.ID, Version: t.Version, Action: pluginapi.ToolAction(t.Action), MCPTool: t.MCPTool, Description: t.Description,
		})
	}
	return pluginapi.ManifestV2{
		Schema: 2, API: SupportedAPI, ID: m.ID, Version: m.Version, Name: m.Name, Description: m.Description,
		Runtime:        &pluginapi.ManifestV2Runtime{Command: m.Command, EnvAllow: m.EnvAllow},
		Contributes:    &pluginapi.ManifestV2Contributes{Tools: tools},
		SettingsSchema: m.SettingsSchema,
	}
}

// parseSchema2 validates against the contract's schema, then applies the rules
// a schema can't express.
func parseSchema2(raw []byte) (pluginapi.ManifestV2, error) {
	fail := func(err error) (pluginapi.ManifestV2, error) {
		return pluginapi.ManifestV2{}, fmt.Errorf("invalid %s: %w", ManifestName, err)
	}
	schema, err := pluginapi.Schema("manifest-v2")
	if err != nil {
		return fail(err)
	}
	var document any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	if err := decoder.Decode(&document); err != nil {
		return fail(err)
	}
	if decoder.More() {
		return fail(errors.New("unexpected data after the manifest"))
	}
	if err := schema.Validate(document); err != nil {
		return fail(err)
	}
	var m pluginapi.ManifestV2
	if err := json.Unmarshal(raw, &m); err != nil {
		return fail(err)
	}
	if err := checkSchema2(m); err != nil {
		return fail(err)
	}
	return m, nil
}

func checkSchema2(m pluginapi.ManifestV2) error {
	if m.API != SupportedAPI {
		return fmt.Errorf("plugin api %q is not supported; this Commander speaks %q", m.API, SupportedAPI)
	}
	if reservedVersion(m.Version) {
		return fmt.Errorf("plugin version %q is reserved: the plugin's data directory and log use that name", m.Version)
	}
	if len(m.Name) > 128 || len(m.Description) > maxDescription {
		return errors.New("plugin name and description must be short")
	}
	if m.Runtime != nil {
		if err := validCommand(m.Runtime.Command); err != nil {
			return err
		}
	}
	// An empty object means the plugin takes no settings.
	if hasSettings(m.SettingsSchema) {
		if _, err := resolveObjectSchema(m.SettingsSchema); err != nil {
			return fmt.Errorf("settings_schema: %w", err)
		}
	}
	own := func(point string, ids []string) error {
		seen := map[string]bool{}
		for _, id := range ids {
			if id != m.ID && !strings.HasPrefix(id, m.ID+".") {
				return fmt.Errorf("%s id %q must start with the plugin id %q", point, id, m.ID+".")
			}
			if seen[id] {
				return fmt.Errorf("%s id %q is repeated", point, id)
			}
			seen[id] = true
		}
		return nil
	}
	var extensionPoints []string
	for _, p := range m.ExtensionPoints {
		extensionPoints = append(extensionPoints, p.ID)
	}
	if err := own("extension point", extensionPoints); err != nil {
		return err
	}
	var methods []string
	for _, method := range m.Methods {
		methods = append(methods, method.Name)
	}
	if err := own("method", methods); err != nil {
		return err
	}
	if len(m.Methods) > 0 && m.Runtime == nil {
		return errors.New("methods need a runtime to answer them")
	}
	if err := checkRequires(m); err != nil {
		return err
	}
	c := m.Contributes
	if c == nil {
		return nil
	}
	for _, policy := range systemExtensionPolicies {
		if err := policy.check(m.ID, c.Extensions[policy.point]); err != nil {
			return err
		}
	}
	ids := map[string][]string{}
	for _, v := range c.NavModes {
		if v.Order != nil || v.Trailing {
			return fmt.Errorf("mode %q: only system plugins set order or trailing", v.ID)
		}
		ids["nav.modes"] = append(ids["nav.modes"], v.ID)
	}
	for _, v := range c.NavGroups {
		ids["nav.groups"] = append(ids["nav.groups"], v.ID)
	}
	for _, v := range c.Pages {
		if v.Kind == pluginapi.PageKindNative {
			return fmt.Errorf("page %q: only system plugins provide native pages", v.ID)
		}
		ui := pluginapi.ManifestV2CapabilitiesUIPage
		if v.Kind == pluginapi.PageKindPanel {
			ui = pluginapi.ManifestV2CapabilitiesUIPanel
		}
		if m.Capabilities == nil || !slices.Contains(m.Capabilities.UI, ui) {
			return fmt.Errorf("page %q: declare capabilities.ui %q", v.ID, ui)
		}
		if v.Kind == pluginapi.PageKindDeclarative && v.Source == "" && m.Runtime == nil {
			return fmt.Errorf("page %q has no source file, so it needs a runtime to render it", v.ID)
		}
		ids["pages"] = append(ids["pages"], v.ID)
		ids["page sources"] = append(ids["page sources"], v.Sources...)
	}
	for _, v := range c.NavPlaces {
		if !slices.Contains(ids["pages"], v.Page) {
			return fmt.Errorf("place %q opens page %q, which the manifest does not contribute", v.ID, v.Page)
		}
		ids["nav.places"] = append(ids["nav.places"], v.ID)
	}
	for _, v := range c.Themes {
		if v.Tokens != nil {
			return fmt.Errorf("theme %q: leave tokens out; Commander reads them from the theme's file", v.ID)
		}
		ids["themes"] = append(ids["themes"], v.ID)
	}
	for _, v := range c.Layouts {
		if v.Arrangement != nil {
			return fmt.Errorf("layout %q: leave arrangement out; Commander reads it from the layout's template_file", v.ID)
		}
		ids["layouts"] = append(ids["layouts"], v.ID)
	}
	for _, v := range c.Commands {
		ids["commands"] = append(ids["commands"], v.ID)
	}
	for _, v := range c.StateSections {
		ids["state.sections"] = append(ids["state.sections"], v.ID)
	}
	mcpNames := map[string]bool{}
	for _, v := range c.Tools {
		if v.ID == m.ID || len(v.Description) > maxDescription {
			return fmt.Errorf("tool id %q must start with %q and have a short description", v.ID, m.ID+".")
		}
		if mcpNames[v.MCPTool] {
			return fmt.Errorf("mcp_tool %q is repeated", v.MCPTool)
		}
		mcpNames[v.MCPTool] = true
		ids["tools"] = append(ids["tools"], v.ID)
	}
	for _, point := range slices.Sorted(maps.Keys(ids)) {
		if err := own(point, ids[point]); err != nil {
			return err
		}
	}
	if err := checkRoutes(c.Routes); err != nil {
		return err
	}
	if err := checkHookEntries(m); err != nil {
		return err
	}
	return checkEvents(m)
}

func hasSettings(schema json.RawMessage) bool {
	var members map[string]json.RawMessage
	return len(schema) != 0 && !(json.Unmarshal(schema, &members) == nil && len(members) == 0)
}

// packageFiles lists the files a manifest points at inside its package.
func packageFiles(m pluginapi.ManifestV2) []string {
	var files []string
	if c := m.Contributes; c != nil {
		for _, t := range c.Themes {
			files = append(files, t.File)
		}
		for _, p := range c.Pages {
			files = append(files, p.Source, p.Entry)
		}
		for _, l := range c.Layouts {
			files = append(files, l.TemplateFile)
		}
	}
	return slices.DeleteFunc(files, func(f string) bool { return f == "" })
}

// toolContributions returns the tools in the form the install probe reads.
func toolContributions(m pluginapi.ManifestV2) []ToolContribution {
	if m.Contributes == nil {
		return nil
	}
	var out []ToolContribution
	for _, t := range m.Contributes.Tools {
		out = append(out, ToolContribution{
			MCPTool: t.MCPTool, ID: t.ID, Version: t.Version, Action: toolregistry.Action(t.Action), Description: t.Description,
		})
	}
	return out
}
