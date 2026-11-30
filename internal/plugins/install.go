package plugins

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// InstallOptions adjusts an install. Reserved lists tool IDs already taken by
// compiled tools, so a plugin cannot shadow them.
type InstallOptions struct {
	Reserved []string
	// environ overrides the parent environment for the probe; tests set it.
	environ func() []string
	// A release install sets these from the staged release: where it came
	// from, what was consented to, and the package digest consent named.
	source  *ReleaseSource
	consent *Consent
	digest  string
}

// Install copies the package at src into the state directory, probes it once
// over MCP, freezes its tool schemas and pins its digest. Installing grants
// nothing. Installing another version of an installed plugin replaces it; the
// plugin's data directory is kept.
func Install(ctx context.Context, stateDir, src string, opts InstallOptions) (Record, error) {
	manifest, err := ReadManifest(src)
	if err != nil {
		return Record{}, err
	}
	installed, err := List(stateDir)
	if err != nil {
		return Record{}, err
	}
	// A local folder would drop the pinned publisher key, and the next
	// release update would then trust whatever key it carries.
	if i := slices.IndexFunc(installed, func(r Record) bool { return r.ID == manifest.ID }); i >= 0 && installed[i].Source != nil && opts.source == nil {
		return Record{}, fmt.Errorf("plugin %s is installed from the GitHub release %s with a pinned publisher key; "+
			"update it with agentctl plugin update %s, or remove it before installing a local folder", manifest.ID, installed[i].Source.Repository, manifest.ID)
	}
	contributed := toolContributions(manifest)
	for _, t := range contributed {
		if slices.Contains(opts.Reserved, t.ID) {
			return Record{}, fmt.Errorf("tool id %q is already registered by Commander", t.ID)
		}
		for _, other := range installed {
			if other.ID == manifest.ID {
				continue
			}
			if slices.ContainsFunc(other.Tools, func(o ToolRecord) bool { return o.ID == t.ID }) {
				return Record{}, fmt.Errorf("tool id %q is already provided by plugin %s", t.ID, other.ID)
			}
		}
	}

	root := Root(stateDir)
	if err := ensurePrivateDir(root); err != nil {
		return Record{}, err
	}
	staging, err := os.MkdirTemp(root, ".staging-")
	if err != nil {
		return Record{}, err
	}
	defer os.RemoveAll(staging)
	pkg := filepath.Join(staging, "pkg")
	if err := os.Mkdir(pkg, 0o700); err != nil {
		return Record{}, err
	}
	if err := copyPackage(src, pkg); err != nil {
		return Record{}, fmt.Errorf("copy plugin package: %w", err)
	}
	digest, err := Digest(pkg)
	if err != nil {
		return Record{}, err
	}
	if opts.digest != "" && digest != opts.digest {
		return Record{}, fmt.Errorf("the package is %s, not the %s that was consented to", digest, opts.digest)
	}
	consent := opts.consent
	if consent == nil {
		// Installing a local folder is the consent to what it declares.
		consent = &Consent{Capabilities: ManifestConsent(manifest), At: time.Now().UTC().Truncate(time.Second)}
	}
	record := Record{
		Source: opts.source, Consent: consent,
		ID: manifest.ID, Version: manifest.Version, Name: manifest.Name, Description: manifest.Description,
		Digest: digest, InstalledAt: time.Now().UTC().Truncate(time.Second), Tools: []ToolRecord{},
		API: manifest.API, Capabilities: manifest.Capabilities, Requires: manifest.Requires,
		Contributes: manifest.Contributes, ExtensionPoints: manifest.ExtensionPoints, Methods: manifest.Methods,
	}
	if hasSettings(manifest.SettingsSchema) {
		record.SettingsSchema = manifest.SettingsSchema
	}
	for _, file := range packageFiles(manifest) {
		if info, err := os.Stat(filepath.Join(pkg, filepath.FromSlash(file))); err != nil || !info.Mode().IsRegular() {
			return Record{}, fmt.Errorf("%s names %s, which is not a file in the package", ManifestName, file)
		}
	}
	if err := checkAppearance(manifest, pkg); err != nil {
		return Record{}, err
	}
	if err := checkStaticPages(manifest, pkg); err != nil {
		return Record{}, err
	}
	// A plugin with no runtime has nothing to start.
	if runtime := manifest.Runtime; runtime != nil {
		record.Command, record.EnvAllow = runtime.Command, runtime.EnvAllow
		probe := record.launch(stateDir)
		probe.dir, probe.dataDir, probe.logPath = pkg, filepath.Join(staging, "data"), filepath.Join(staging, "probe.log")
		if opts.environ != nil {
			probe.environ = opts.environ
		}
		if !strings.ContainsRune(runtime.Command[0], '/') {
			if program, err := probe.program(); err == nil {
				record.Program = program
			}
		}
		record.Tools, err = probeTools(ctx, probe, contributed)
		if err != nil {
			if log, _ := readLimited(probe.logPath, 4<<10); len(bytes.TrimSpace(log)) > 0 {
				err = fmt.Errorf("%w\nplugin stderr:\n%s", err, bytes.TrimSpace(log))
			}
			return Record{}, err
		}
	}

	// An upgrade must still serve every existing grant of the plugin's tools:
	// the service can't load grants it can't bind. Nothing is changed until
	// the check passes.
	if err := checkGrantsServed(stateDir, installed, record); err != nil {
		return Record{}, err
	}

	dest := record.Dir(stateDir)
	if reservedVersion(record.Version) {
		return Record{}, fmt.Errorf("plugin version %q is reserved", record.Version)
	}
	if err := ensurePrivateDir(filepath.Dir(dest)); err != nil {
		return Record{}, err
	}
	if err := os.RemoveAll(dest); err != nil {
		return Record{}, err
	}
	if err := os.Rename(pkg, dest); err != nil {
		return Record{}, err
	}
	var previous *Record
	next := slices.DeleteFunc(installed, func(r Record) bool {
		if r.ID == record.ID {
			old := r
			previous = &old
			return true
		}
		return false
	})
	// An upgrade keeps a disabled plugin disabled, and keeps the version it
	// replaced for rollback. Reinstalling the same version keeps the older one.
	if previous != nil {
		record.Disabled = previous.Disabled
		if previous.Version != record.Version {
			kept := *previous
			kept.Previous = nil
			record.Previous = &kept
		} else {
			record.Previous = previous.Previous
		}
	}
	if err := saveInstalled(stateDir, append(next, record)); err != nil {
		return Record{}, err
	}
	keep := []string{record.Version}
	if record.Previous != nil {
		keep = append(keep, record.Previous.Version)
	}
	pruneVersions(stateDir, record.ID, keep)
	return record, nil
}

// pruneVersions deletes every version directory of a plugin except keep. An
// upgrade keeps the previous version, so a worker that started with it can
// still restart its process after the service binds the new one.
func pruneVersions(stateDir, id string, keep []string) {
	entries, err := os.ReadDir(filepath.Join(Root(stateDir), id))
	if err != nil {
		return
	}
	for _, entry := range entries {
		if entry.IsDir() && !reservedVersion(entry.Name()) && !slices.Contains(keep, entry.Name()) {
			_ = os.RemoveAll(filepath.Join(Root(stateDir), id, entry.Name()))
		}
	}
}

// checkGrantsServed refuses an install that would leave a grant the new
// version can't serve: a tool it no longer provides, a version it doesn't
// provide, or settings its settings_schema rejects. It names each grant, so
// the operator can revoke it before installing and grant again after.
func checkGrantsServed(stateDir string, installed []Record, next Record) error {
	ids := map[string]bool{}
	for _, r := range installed {
		if r.ID == next.ID {
			for _, t := range r.Tools {
				ids[t.ID] = true
			}
		}
	}
	provided := map[string]ToolRecord{}
	for _, t := range next.Tools {
		ids[t.ID] = true
		provided[t.ID] = t
	}
	file, err := readGrants(stateDir)
	if err != nil {
		return err
	}
	var problems []string
	for _, project := range file.Projects {
		for id, raw := range project.Tools {
			if !ids[id] {
				continue
			}
			version, settings, err := parseGrant(raw)
			where := fmt.Sprintf("%s@%d for %s", id, version, project.Path)
			tool, ok := provided[id]
			switch {
			case err != nil:
				problems = append(problems, fmt.Sprintf("%s: %v", id+" for "+project.Path, err))
			case !ok:
				problems = append(problems, where+": version "+next.Version+" no longer provides this tool")
			case tool.Version != version:
				problems = append(problems, fmt.Sprintf("%s: version %s provides tool version %d", where, next.Version, tool.Version))
			default:
				if err := validateSettings(next, settings); err != nil {
					problems = append(problems, fmt.Sprintf("%s: %v", where, err))
				}
			}
		}
	}
	if len(problems) == 0 {
		return nil
	}
	slices.Sort(problems)
	return fmt.Errorf("installing %s %s would leave grants it can't serve, and the service could not load its grants:\n  %s\n"+
		"Revoke these grants (agentctl plugin revoke <tool> --project <path>), install, then grant the new versions",
		next.ID, next.Version, strings.Join(problems, "\n  "))
}

// parseGrant reads a grant value as the tool registry does: a bare version,
// or an object with version and settings.
func parseGrant(raw json.RawMessage) (int, json.RawMessage, error) {
	var version int
	if err := json.Unmarshal(raw, &version); err == nil {
		return version, nil, nil
	}
	var grant struct {
		Version  int             `json:"version"`
		Settings json.RawMessage `json:"settings,omitempty"`
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&grant); err != nil {
		return 0, nil, errors.New("expected a tool version or an object with version and settings")
	}
	return grant.Version, grant.Settings, nil
}

// probeTools starts the plugin once and reads each contributed tool's schema.
func probeTools(ctx context.Context, l launch, contributed []ToolContribution) ([]ToolRecord, error) {
	ctx, cancel := context.WithTimeout(ctx, defaultStartTimeout)
	defer cancel()
	session, _, err := l.connect(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer session.Close()
	// A runtime may serve routes or pages and no tools.
	if len(contributed) == 0 {
		return []ToolRecord{}, nil
	}
	listed := map[string]*mcp.Tool{}
	for tool, err := range session.Tools(ctx, nil) {
		if err != nil {
			return nil, fmt.Errorf("list plugin tools: %w", err)
		}
		listed[tool.Name] = tool
	}
	records := make([]ToolRecord, 0, len(contributed))
	for _, c := range contributed {
		tool, ok := listed[c.MCPTool]
		if !ok {
			return nil, fmt.Errorf("plugin does not serve the MCP tool %q it contributes", c.MCPTool)
		}
		schema, err := json.Marshal(tool.InputSchema)
		if err != nil || tool.InputSchema == nil {
			return nil, fmt.Errorf("MCP tool %q has no input schema", c.MCPTool)
		}
		if _, err := resolveObjectSchema(schema); err != nil {
			return nil, fmt.Errorf("MCP tool %q input schema: %w", c.MCPTool, err)
		}
		description := strings.TrimSpace(c.Description)
		if description == "" {
			description = strings.TrimSpace(tool.Description)
		}
		if description == "" || len(description) > maxDescription {
			return nil, fmt.Errorf("tool %q needs a description of at most %d bytes", c.ID, maxDescription)
		}
		record := ToolRecord{ID: c.ID, Version: c.Version, MCPTool: c.MCPTool, Description: description, InputSchema: schema}
		if c.Action == "write" {
			record.Action = c.Action
		}
		records = append(records, record)
	}
	return records, nil
}

// Remove uninstalls a plugin and withdraws every grant of its tools. The
// plugin's data directory and log are deleted with it.
func Remove(stateDir, id string) (Record, error) {
	installed, err := List(stateDir)
	if err != nil {
		return Record{}, err
	}
	index := slices.IndexFunc(installed, func(r Record) bool { return r.ID == id })
	if index < 0 {
		return Record{}, fmt.Errorf("plugin %s is not installed", id)
	}
	record := installed[index]
	ids := make([]string, 0, len(record.Tools))
	for _, t := range record.Tools {
		ids = append(ids, t.ID)
	}
	if err := revokeTools(stateDir, "", ids); err != nil {
		return Record{}, err
	}
	if err := saveInstalled(stateDir, slices.Delete(installed, index, index+1)); err != nil {
		return Record{}, err
	}
	if !pluginID.MatchString(record.ID) {
		return record, errors.New("refusing to delete files for an invalid plugin id")
	}
	// Removing forgets the pinned key with the record, and any staged release.
	staged, _ := stagedDir(stateDir, record.ID)
	return record, errors.Join(os.RemoveAll(filepath.Join(Root(stateDir), record.ID)), os.RemoveAll(staged))
}

// ErrNoPrevious reports a rollback of a plugin with no kept previous version.
var ErrNoPrevious = errors.New("no previous version is kept for this plugin")

// Rollback makes the kept previous version current again, and keeps the
// version it replaces as the new previous one, so a second rollback undoes
// the first. The previous files must still match their digest and serve every
// grant of the plugin's tools. Nothing runs: the version was probed when it
// was installed. The plugin stays enabled or disabled as it was.
func Rollback(stateDir, id string) (Record, error) {
	installed, err := List(stateDir)
	if err != nil {
		return Record{}, err
	}
	index := slices.IndexFunc(installed, func(r Record) bool { return r.ID == id })
	if index < 0 {
		return Record{}, fmt.Errorf("%w: %s", ErrNotInstalled, id)
	}
	current := installed[index]
	if current.Previous == nil {
		return Record{}, fmt.Errorf("%w: %s", ErrNoPrevious, id)
	}
	previous := *current.Previous
	if err := previous.check(stateDir); err != nil {
		return Record{}, fmt.Errorf("previous version %s of %s: %w", previous.Version, id, err)
	}
	if current.Source != nil && previous.Source != nil &&
		current.Source.PublisherKey.Fingerprint != previous.Source.PublisherKey.Fingerprint {
		return Record{}, fmt.Errorf("previous version %s of %s is signed by another publisher key", previous.Version, id)
	}
	// As with a local install, a rollback must not drop the pinned key.
	if current.Source != nil && previous.Source == nil {
		return Record{}, fmt.Errorf("previous version %s of %s was installed from a local folder; rolling back would drop the pinned publisher key, so remove the plugin and install the folder instead", previous.Version, id)
	}
	if err := checkGrantsServed(stateDir, installed, previous); err != nil {
		return Record{}, err
	}
	replaced := current
	replaced.Previous = nil
	previous.Previous, previous.Disabled = &replaced, current.Disabled
	installed[index] = previous
	if err := saveInstalled(stateDir, installed); err != nil {
		return Record{}, err
	}
	return previous, nil
}
