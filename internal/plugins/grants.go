package plugins

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
)

const grantsName = "tool-grants.json"

// grantFile mirrors the toolregistry grant format. Each tool value stays raw
// so grants for compiled tools pass through untouched.
type grantFile struct {
	Projects []grantProject `json:"projects"`
}

type grantProject struct {
	Path  string                     `json:"path"`
	Tools map[string]json.RawMessage `json:"tools"`
}

func readGrants(stateDir string) (grantFile, error) {
	path := filepath.Join(stateDir, grantsName)
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return grantFile{Projects: []grantProject{}}, nil
	}
	if err != nil {
		return grantFile{}, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return grantFile{}, fmt.Errorf("%s must be a private regular file", grantsName)
	}
	raw, err := readLimited(path, 64<<10)
	if err != nil {
		return grantFile{}, err
	}
	return parseGrantFile(raw)
}

func parseGrantFile(raw []byte) (grantFile, error) {
	if len(raw) > 64<<10 {
		return grantFile{}, fmt.Errorf("%s is too large", grantsName)
	}
	var file grantFile
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&file); err != nil || file.Projects == nil {
		return grantFile{}, fmt.Errorf("read %s: expected an explicit projects array", grantsName)
	}
	return file, nil
}

func encodeGrants(file grantFile) ([]byte, error) {
	file.Projects = slices.DeleteFunc(file.Projects, func(p grantProject) bool { return len(p.Tools) == 0 })
	raw, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(raw, '\n'), nil
}

func writeGrants(stateDir string, file grantFile) error {
	raw, err := encodeGrants(file)
	if err != nil {
		return err
	}
	return writePrivate(filepath.Join(stateDir, grantsName), raw)
}

// Grant authorizes one installed plugin tool version for a project checkout.
// A running service binds it for the next coordinator in that checkout.
func Grant(stateDir, toolID string, version int, project string, settings json.RawMessage) error {
	record, tool, err := findTool(stateDir, toolID)
	if err != nil {
		return err
	}
	clean, value, err := prepareGrant(record, tool, toolID, version, project, settings)
	if err != nil {
		return err
	}
	file, err := readGrants(stateDir)
	if err != nil {
		return err
	}
	if err := applyGrant(&file, clean, toolID, value); err != nil {
		return err
	}
	return writeGrants(stateDir, file)
}

// GrantSnapshot applies the existing plugin-grant validation and mutation to
// one explicit grant-file snapshot using caller-supplied installed records.
// The caller must supply a trusted current plugin generation, authorize the
// change and commit the returned bytes atomically. This is not a grant or a
// store by itself. Legacy JSON parsing semantics are unchanged.
func GrantSnapshot(raw []byte, installed []Record, toolID string, version int, project string, settings json.RawMessage) ([]byte, error) {
	record, tool, err := findToolInRecords(installed, toolID)
	if err != nil {
		return nil, err
	}
	clean, value, err := prepareGrant(record, tool, toolID, version, project, settings)
	if err != nil {
		return nil, err
	}
	file, err := parseGrantFile(raw)
	if err != nil {
		return nil, err
	}
	if err := applyGrant(&file, clean, toolID, value); err != nil {
		return nil, err
	}
	return encodeGrants(file)
}

func prepareGrant(record Record, tool ToolRecord, toolID string, version int, project string, settings json.RawMessage) (string, json.RawMessage, error) {
	if tool.Version != version {
		return "", nil, fmt.Errorf("plugin %s provides %s version %d, not %d", record.ID, toolID, tool.Version, version)
	}
	if err := validateSettings(record, settings); err != nil {
		return "", nil, err
	}
	clean := filepath.Clean(project)
	if !filepath.IsAbs(clean) {
		return "", nil, errors.New("grant a project by its absolute path")
	}
	if info, err := os.Stat(clean); err != nil || !info.IsDir() {
		return "", nil, fmt.Errorf("project %s must be an existing directory", clean)
	}
	value, err := json.Marshal(struct {
		Version  int             `json:"version"`
		Settings json.RawMessage `json:"settings,omitempty"`
	}{version, settings})
	return clean, value, err
}

func applyGrant(file *grantFile, project, toolID string, value json.RawMessage) error {
	index := slices.IndexFunc(file.Projects, func(p grantProject) bool { return filepath.Clean(p.Path) == project })
	if index < 0 {
		file.Projects = append(file.Projects, grantProject{Path: project, Tools: map[string]json.RawMessage{}})
		index = len(file.Projects) - 1
	}
	if file.Projects[index].Tools == nil {
		return errors.New("project tool grants must be an object")
	}
	file.Projects[index].Tools[toolID] = value
	return nil
}

// Revoke withdraws a tool from one project, or from every project when
// project is empty.
func Revoke(stateDir, toolID, project string) error {
	if project != "" {
		project = filepath.Clean(project)
	}
	return revokeTools(stateDir, project, []string{toolID})
}

func revokeTools(stateDir, project string, ids []string) error {
	file, err := readGrants(stateDir)
	if err != nil {
		return err
	}
	if !applyRevocations(&file, project, ids) {
		return nil
	}
	return writeGrants(stateDir, file)
}

// RevokeSnapshot withdraws the selected tool IDs from one project, or every
// project if project is empty. Passing all tools of a removed plugin matches
// the existing removal behavior. With no changes, it returns the original
// bytes unchanged. Commit and authorization are the caller's responsibility.
func RevokeSnapshot(raw []byte, project string, ids []string) ([]byte, bool, error) {
	if project != "" {
		project = filepath.Clean(project)
	}
	file, err := parseGrantFile(raw)
	if err != nil {
		return nil, false, err
	}
	if !applyRevocations(&file, project, ids) {
		return bytes.Clone(raw), false, nil
	}
	updated, err := encodeGrants(file)
	return updated, true, err
}

func applyRevocations(file *grantFile, project string, ids []string) bool {
	changed := false
	for _, p := range file.Projects {
		if project != "" && filepath.Clean(p.Path) != project {
			continue
		}
		for _, id := range ids {
			if _, ok := p.Tools[id]; ok {
				delete(p.Tools, id)
				changed = true
			}
		}
	}
	return changed
}

func findTool(stateDir, toolID string) (Record, ToolRecord, error) {
	installed, err := List(stateDir)
	if err != nil {
		return Record{}, ToolRecord{}, err
	}
	return findToolInRecords(installed, toolID)
}

func findToolInRecords(installed []Record, toolID string) (Record, ToolRecord, error) {
	for _, r := range installed {
		for _, t := range r.Tools {
			if t.ID == toolID {
				return r, t, nil
			}
		}
	}
	return Record{}, ToolRecord{}, fmt.Errorf("no installed plugin provides %s", toolID)
}

func validateSettings(record Record, settings json.RawMessage) error {
	if len(record.SettingsSchema) == 0 {
		if len(settings) != 0 {
			return fmt.Errorf("plugin %s does not accept project settings", record.ID)
		}
		return nil
	}
	resolved, err := resolveObjectSchema(record.SettingsSchema)
	if err != nil {
		return err
	}
	if len(settings) == 0 {
		settings = json.RawMessage(`{}`)
	}
	var value map[string]any
	if err := json.Unmarshal(settings, &value); err != nil || value == nil {
		return errors.New("plugin settings must be a JSON object")
	}
	if err := resolved.Validate(value); err != nil {
		return fmt.Errorf("plugin settings do not match the plugin's settings_schema: %w", err)
	}
	return nil
}

// ProjectGrant is one tool granted to one project checkout in tool-grants.json.
type ProjectGrant struct {
	Project  string          `json:"project"`
	Tool     string          `json:"tool"`
	Version  int             `json:"version"`
	Settings json.RawMessage `json:"settings,omitempty"`
}

// Grants lists every grant in tool-grants.json, compiled tools included, in
// file order. An entry that does not carry a version is skipped.
func Grants(stateDir string) ([]ProjectGrant, error) {
	file, err := readGrants(stateDir)
	if err != nil {
		return nil, err
	}
	return listGrants(file), nil
}

// GrantsSnapshot lists grants from explicit snapshot bytes with the same
// legacy filtering and ordering as Grants. It grants no authority.
func GrantsSnapshot(raw []byte) ([]ProjectGrant, error) {
	file, err := parseGrantFile(raw)
	if err != nil {
		return nil, err
	}
	return listGrants(file), nil
}

func listGrants(file grantFile) []ProjectGrant {
	var out []ProjectGrant
	for _, p := range file.Projects {
		ids := make([]string, 0, len(p.Tools))
		for id := range p.Tools {
			ids = append(ids, id)
		}
		slices.Sort(ids)
		for _, id := range ids {
			// The live tool registry also accepts a bare positive version.
			// Include those legacy entries even when a tool is unavailable.
			var version int
			if json.Unmarshal(p.Tools[id], &version) == nil && version > 0 {
				out = append(out, ProjectGrant{Project: filepath.Clean(p.Path), Tool: id, Version: version})
				continue
			}
			var value struct {
				Version  int             `json:"version"`
				Settings json.RawMessage `json:"settings"`
			}
			if json.Unmarshal(p.Tools[id], &value) != nil || value.Version < 1 {
				continue
			}
			out = append(out, ProjectGrant{Project: filepath.Clean(p.Path), Tool: id, Version: value.Version, Settings: value.Settings})
		}
	}
	return out
}
