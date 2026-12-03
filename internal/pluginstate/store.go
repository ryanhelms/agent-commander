// Package pluginstate keeps each plugin's state sections in its own files,
// outside the service's state.json. A core mutation that fails and rolls the
// run state back never reaches a section, and an older build that knows
// nothing of sections ignores their folder.
//
// Layout under the store's directory (DirName in the service's state
// directory):
//
//	<plugin-id>/<section-id>.json                    a device section
//	<plugin-id>/<section-id>/<sha256(project)>.json  one project's value
//	<file>.v<N>.bak                                  the value as version N stored it,
//	                                                 kept before a newer version first
//	                                                 overwrites it, never replaced
//
// Each file is one Document. A plugin reaches only the sections it
// registered, through the Handle that Register returns.
package pluginstate

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"sync"

	"github.com/google/jsonschema-go/jsonschema"

	pluginapi "agentcommander/plugin-api"
)

// DirName is the store's folder in the service's state directory.
const DirName = "plugin-state"

const (
	// MaxSchemaBytes caps a section's declared schema.
	MaxSchemaBytes = 32 << 10
	// MaxValueBytes caps one stored value.
	MaxValueBytes = 1 << 20
	// FormatVersion is the Document envelope's own version.
	FormatVersion = 1
)

// dottedID is common.schema.json's dottedId: plugin and section IDs are
// safe path elements.
var dottedID = regexp.MustCompile(`^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)+$`)

var (
	// ErrNewerVersion: the stored value was written by a newer version of the
	// section, such as before a return to an older build. The file is kept
	// unread and is never overwritten.
	ErrNewerVersion = errors.New("the stored value is from a newer version of this section")
	// ErrCannotMigrate: the stored value's version is older and not one the
	// section migrates from. The file is kept unread and is never overwritten.
	ErrCannotMigrate = errors.New("the stored value's version is not one this section migrates from")
)

// Migration turns a value stored at one version into the next version's
// value. It must not keep or change its argument.
type Migration func(value json.RawMessage) (json.RawMessage, error)

// Section is a section a system plugin registers: the contract declaration
// and its migrations.
type Section struct {
	pluginapi.StateSection
	// Migrations[v] turns a version v value into version v+1. Each version
	// in MigratesFrom needs every step up to Version.
	Migrations map[int]Migration
}

// Document is one stored file.
type Document struct {
	Format  int             `json:"format"`
	Plugin  string          `json:"plugin"`
	Section string          `json:"section"`
	Version int             `json:"version"`
	Project string          `json:"project,omitempty"`
	Value   json.RawMessage `json:"value"`
}

// Store holds every registered section. Its lock is a leaf: the service
// takes s.mu first and the store's lock second, and the store never calls
// out to the service. An Update function runs under the store's lock: it
// must not call the store, and must not take the service's lock, or it
// deadlocks against a handler that holds s.mu and reads a section.
type Store struct {
	dir      string
	mu       sync.Mutex
	sections map[string]*section // plugin ID, "/", section ID
}

type section struct {
	plugin   string
	decl     Section
	resolved *jsonschema.Resolved
	values   map[string]json.RawMessage // by project, "" for device; nil value: none stored
}

// Open returns the store for dir. It creates nothing until the first write,
// so a state directory no plugin writes to is unchanged.
func Open(dir string) *Store {
	return &Store{dir: dir, sections: map[string]*section{}}
}

// Register adds a plugin's section and returns the handle that reads and
// writes it. It refuses a malformed declaration, a migration chain with a
// gap, and a section the plugin already registered.
func (s *Store) Register(plugin string, decl Section) (*Handle, error) {
	if !dottedID.MatchString(plugin) || len(plugin) > 64 {
		return nil, fmt.Errorf("plugin ID %q is not a dotted lowercase name", plugin)
	}
	if err := checkDeclaration(decl.StateSection); err != nil {
		return nil, fmt.Errorf("state section %q: %w", decl.ID, err)
	}
	var schema jsonschema.Schema
	if err := json.Unmarshal(decl.Schema, &schema); err != nil || schema.Type != "object" {
		return nil, fmt.Errorf("state section %s: the schema must describe a JSON object", decl.ID)
	}
	resolved, err := schema.Resolve(nil)
	if err != nil {
		return nil, fmt.Errorf("state section %s: the schema must be self-contained: %w", decl.ID, err)
	}
	for _, from := range decl.MigratesFrom {
		if from >= decl.Version {
			return nil, fmt.Errorf("state section %s: it cannot migrate from version %d, which is not older than %d", decl.ID, from, decl.Version)
		}
		for v := from; v < decl.Version; v++ {
			if decl.Migrations[v] == nil {
				return nil, fmt.Errorf("state section %s: no migration from version %d to %d", decl.ID, v, v+1)
			}
		}
	}
	key := plugin + "/" + decl.ID
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sections[key] != nil {
		return nil, fmt.Errorf("state section %s is already registered for %s", decl.ID, plugin)
	}
	sec := &section{plugin: plugin, decl: decl, resolved: resolved, values: map[string]json.RawMessage{}}
	s.sections[key] = sec
	return &Handle{store: s, section: sec}, nil
}

// checkDeclaration checks decl against the contract's state-section schema.
func checkDeclaration(decl pluginapi.StateSection) error {
	if len(decl.Schema) > MaxSchemaBytes {
		return fmt.Errorf("the schema exceeds %d bytes", MaxSchemaBytes)
	}
	raw, err := json.Marshal(decl)
	if err != nil {
		return err
	}
	var document any
	if err := json.Unmarshal(raw, &document); err != nil {
		return err
	}
	contract, err := pluginapi.Schema("state-section")
	if err != nil {
		return err
	}
	return contract.Validate(document)
}

// Handle reads and writes one plugin's one section.
type Handle struct {
	store   *Store
	section *section
}

// Plugin is the owning plugin's ID.
func (h *Handle) Plugin() string { return h.section.plugin }

// Section is the declaration the handle was registered with.
func (h *Handle) Section() pluginapi.StateSection { return h.section.decl.StateSection }

// Get returns the stored value at the section's current version, migrated
// in memory if it was stored by an older version, or nil when none is
// stored. A device section takes project "", a project section the
// project's ID. A read never writes.
func (h *Handle) Get(project string) (json.RawMessage, error) {
	h.store.mu.Lock()
	defer h.store.mu.Unlock()
	value, _, err := h.load(project)
	return clone(value), err
}

// ValidateDocument checks supplied on-disk document bytes using the same
// identity, version, migration and schema checks as Get. It neither reads nor
// writes files or cached values. Registered migration callbacks run under the
// store lock, as they do for Get; callers requiring read-only behavior must
// use trusted callbacks without side effects.
// It preserves Get's permissive JSON decoding, including case-insensitive
// field aliases, and does not bound the complete envelope before decoding.
// It is not strict migration validation and establishes neither provenance
// nor authorization; callers must validate and bound untrusted input first.
func (h *Handle) ValidateDocument(project string, data []byte) (json.RawMessage, int, error) {
	h.store.mu.Lock()
	defer h.store.mu.Unlock()
	value, version, err := h.validateDocument(project, data)
	return clone(value), version, err
}

// Set stores value, or removes the stored value when value is nil. It is
// durable when it returns, whatever happens to the service's run state
// afterwards.
func (h *Handle) Set(project string, value json.RawMessage) error {
	return h.Update(project, func(json.RawMessage) (json.RawMessage, error) { return value, nil })
}

// Update stores what fn returns for the current value (nil when none is
// stored). A nil result removes the stored value. fn runs under the
// store's lock and must not call the store or take the service's lock. When fn or the write
// fails, the stored value and the one Get returns are unchanged.
func (h *Handle) Update(project string, fn func(current json.RawMessage) (json.RawMessage, error)) error {
	h.store.mu.Lock()
	defer h.store.mu.Unlock()
	current, stored, err := h.load(project)
	if err != nil {
		return err
	}
	next, err := fn(clone(current))
	if err != nil {
		return err
	}
	if next != nil {
		if next, err = h.check(next); err != nil {
			return err
		}
	}
	if stored == 0 && next == nil || stored == h.section.decl.Version && bytes.Equal(next, current) {
		return nil
	}
	path := h.path(project)
	// An older version's value stays readable by that version after a
	// return to an older build.
	if stored != 0 && stored != h.section.decl.Version {
		if err := keepBackup(path, stored); err != nil {
			return err
		}
	}
	if next == nil {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		h.section.values[project] = nil
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	doc := Document{
		Format: FormatVersion, Plugin: h.section.plugin, Section: h.section.decl.ID,
		Version: h.section.decl.Version, Project: project, Value: next,
	}
	if err := writeFile(path, doc); err != nil {
		return err
	}
	h.section.values[project] = next
	return nil
}

// load returns the value at the current version and the version it is
// stored at on disk (0 when none is stored). The caller holds the lock.
func (h *Handle) load(project string) (json.RawMessage, int, error) {
	if err := h.checkProject(project); err != nil {
		return nil, 0, err
	}
	if value, cached := h.section.values[project]; cached {
		if value == nil {
			return nil, 0, nil
		}
		return value, h.section.decl.Version, nil
	}
	data, err := os.ReadFile(h.path(project))
	if errors.Is(err, os.ErrNotExist) {
		h.section.values[project] = nil
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	value, version, err := h.validateDocument(project, data)
	if err != nil {
		return nil, 0, err
	}
	if version == h.section.decl.Version {
		// A migrated value is not cached, so the next read still sees the
		// older file until a write replaces it.
		h.section.values[project] = value
	}
	return value, version, nil
}

// validateDocument does not read files or use the section's value cache.
// The caller holds the store lock.
func (h *Handle) validateDocument(project string, data []byte) (json.RawMessage, int, error) {
	if err := h.checkProject(project); err != nil {
		return nil, 0, err
	}
	var doc Document
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, 0, fmt.Errorf("read %s: %w", h.describe(), err)
	}
	if doc.Format != FormatVersion || doc.Plugin != h.section.plugin || doc.Section != h.section.decl.ID || doc.Project != project {
		return nil, 0, fmt.Errorf("read %s: the file belongs to another section or format", h.describe())
	}
	value, err := h.migrate(doc.Version, doc.Value)
	if err != nil {
		return nil, 0, fmt.Errorf("read %s: %w", h.describe(), err)
	}
	if value, err = h.check(value); err != nil {
		return nil, 0, fmt.Errorf("read %s: %w", h.describe(), err)
	}
	return value, doc.Version, nil
}

func (h *Handle) migrate(version int, value json.RawMessage) (json.RawMessage, error) {
	decl := h.section.decl
	switch {
	case version == decl.Version:
		return value, nil
	case version > decl.Version:
		return nil, fmt.Errorf("%w: stored version %d, this build has %d", ErrNewerVersion, version, decl.Version)
	case !slices.Contains(decl.MigratesFrom, version):
		return nil, fmt.Errorf("%w: stored version %d", ErrCannotMigrate, version)
	}
	for v := version; v < decl.Version; v++ {
		next, err := decl.Migrations[v](clone(value))
		if err != nil {
			return nil, fmt.Errorf("migrate from version %d: %w", v, err)
		}
		value = next
	}
	return value, nil
}

// check compacts value and validates it against the section's schema.
func (h *Handle) check(value json.RawMessage) (json.RawMessage, error) {
	if len(value) > MaxValueBytes {
		return nil, fmt.Errorf("the value exceeds %d bytes", MaxValueBytes)
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, value); err != nil {
		return nil, fmt.Errorf("the value is not JSON: %w", err)
	}
	var document any
	if err := json.Unmarshal(compact.Bytes(), &document); err != nil {
		return nil, err
	}
	if err := h.section.resolved.Validate(document); err != nil {
		return nil, fmt.Errorf("the value does not match the section's schema: %w", err)
	}
	return compact.Bytes(), nil
}

func (h *Handle) checkProject(project string) error {
	switch h.section.decl.Scope {
	case pluginapi.StateSectionScopeProject:
		if project == "" {
			return fmt.Errorf("%s is a project section and needs a project", h.describe())
		}
	default:
		if project != "" {
			return fmt.Errorf("%s is a device section and takes no project", h.describe())
		}
	}
	return nil
}

func (h *Handle) path(project string) string {
	base := filepath.Join(h.store.dir, h.section.plugin, h.section.decl.ID)
	if project == "" {
		return base + ".json"
	}
	sum := sha256.Sum256([]byte(project))
	return filepath.Join(base, hex.EncodeToString(sum[:])+".json")
}

func (h *Handle) describe() string {
	return "state section " + h.section.decl.ID + " of " + h.section.plugin
}

// keepBackup copies path to path.v<version>.bak unless that copy exists.
func keepBackup(path string, version int) error {
	backup := path + ".v" + strconv.Itoa(version) + ".bak"
	if _, err := os.Stat(backup); err == nil || !errors.Is(err, os.ErrNotExist) {
		return err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return writeBytes(backup, data)
}

func writeFile(path string, doc Document) error {
	data, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	return writeBytes(path, append(data, '\n'))
}

// writeBytes replaces path atomically, as the service writes state.json.
func writeBytes(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".section-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err = tmp.Write(data); err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(name, path)
}

func clone(value json.RawMessage) json.RawMessage {
	if value == nil {
		return nil
	}
	return append(json.RawMessage(nil), value...)
}
