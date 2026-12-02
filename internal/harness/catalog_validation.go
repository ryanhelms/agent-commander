package harness

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"agentcommander/internal/catalog"
)

type signedCatalogFile struct {
	Version   int     `json:"version"`
	Revision  uint64  `json:"revision"`
	Harnesses []Entry `json:"harnesses"`
}

func decodeSignedCatalog(raw []byte) (signedCatalogFile, error) {
	var file signedCatalogFile
	if err := decodeStrictCatalogJSON(raw, &file); err != nil {
		return file, err
	}
	if file.Version != 1 || file.Revision == 0 || file.Harnesses == nil || len(file.Harnesses) > 128 {
		return file, errors.New("expected a version 1 Harnesses catalog with a positive revision and at most 128 entries")
	}
	builtins, err := Catalog()
	if err != nil {
		return file, err
	}
	managed := make(map[string]Entry, 2)
	for _, entry := range builtins {
		if entry.Managed {
			managed[entry.ID] = entry
		}
	}
	seen := make(map[string]bool, len(file.Harnesses))
	for i, e := range file.Harnesses {
		if !entryID.MatchString(e.ID) || seen[e.ID] {
			return file, fmt.Errorf("invalid or duplicate Harnesses catalog ID at entry %d", i+1)
		}
		seen[e.ID] = true
		if err := validateSignedEntry(e, managed[e.ID]); err != nil {
			return file, fmt.Errorf("invalid Harnesses catalog entry %q: %w", e.ID, err)
		}
	}
	return file, nil
}

var (
	executableName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,63}$`)
	envName        = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)
)

func validateSignedEntry(e, builtin Entry) error {
	if strings.TrimSpace(e.Name) == "" || !catalogText(e.Name, 128) || !catalogText(e.Vendor, 128) ||
		(e.Kind != "agent" && e.Kind != "runner") || len(e.Binaries)+len(e.Apps) == 0 {
		return errors.New("entry requires a name, a supported kind and a binary or app")
	}
	switch e.Group {
	case "vendor", "open_source", "ide", "runner":
	default:
		return errors.New("unsupported entry group")
	}
	if e.Managed != builtin.Managed || (builtin.Managed &&
		(e.Kind != builtin.Kind || e.Verified != builtin.Verified || e.ACPAdapter != builtin.ACPAdapter ||
			!reflect.DeepEqual(e.Binaries, builtin.Binaries) || len(e.Apps) != 0 ||
			!reflect.DeepEqual(e.VersionArgs, builtin.VersionArgs) || !reflect.DeepEqual(e.Status, builtin.Status) ||
			!reflect.DeepEqual(e.Login, builtin.Login) || !reflect.DeepEqual(e.Profile, builtin.Profile) ||
			!reflect.DeepEqual(e.Credentials, builtin.Credentials) || !reflect.DeepEqual(e.CredentialEnv, builtin.CredentialEnv) ||
			e.KeychainService != builtin.KeychainService)) {
		return errors.New("managed harness must preserve its built-in provider and credential identity")
	}
	if !builtin.Managed && (e.Profile != nil || acpOverride[e.ACPAdapter] != "") {
		return errors.New("managed profile and adapter identities are reserved for their built-in harness")
	}
	if e.Website != "" {
		if !catalogText(e.Website, 4096) || catalog.ValidateProofURL(e.Website) != nil {
			return errors.New("invalid HTTPS website")
		}
	}
	if !catalogList(e.Binaries, 8, executableName.MatchString) ||
		e.ACPAdapter != "" && !executableName.MatchString(e.ACPAdapter) ||
		!catalogList(e.Apps, 8, func(path string) bool { return filepath.IsAbs(path) && catalogPath(path) }) {
		return errors.New("invalid executable, adapter or application")
	}
	argv := func(items []string) bool {
		return catalogList(items, 32, func(arg string) bool { return catalogText(arg, 4096) })
	}
	if !argv(e.Install) || !argv(e.Login) || !argv(e.VersionArgs) ||
		len(e.Install) != 0 && !executableName.MatchString(e.Install[0]) ||
		e.InstallScript != "" && (len(e.Install) != 0 || strings.TrimSpace(e.InstallScript) == "" || !catalogText(e.InstallScript, 4096)) {
		return errors.New("invalid install, login or version command")
	}
	if p := e.Status; p != nil {
		if len(p.Args) == 0 || !argv(p.Args) || p.Parse != "exit" && p.Parse != "json" && p.Parse != "text" {
			return errors.New("invalid status probe")
		}
		for _, field := range []string{p.SignedInField, p.AccountField, p.PlanField, p.MethodField, p.ExpiresField, p.SignedOutMatch} {
			if !catalogText(field, 256) {
				return errors.New("invalid status probe field")
			}
		}
	}
	if !catalogList(e.Credentials, 32, catalogPath) || !catalogList(e.Watch, 32, catalogPath) ||
		!catalogList(e.CredentialEnv, 32, envName.MatchString) || !catalogText(e.KeychainService, 256) {
		return errors.New("invalid credential or watch declaration")
	}

	if !catalogList(e.Models, 32, func(model string) bool {
		return strings.TrimSpace(model) != "" && catalogText(model, 100)
	}) {
		return errors.New("invalid model list")
	}
	return nil
}

func catalogText(value string, limit int) bool {
	return len(value) <= limit && strings.IndexFunc(value, unicode.IsControl) < 0
}

func catalogPath(path string) bool {
	if !catalogText(path, 1024) || filepath.Clean(path) != path {
		return false
	}
	return path == "~" || filepath.IsAbs(path) && path != "/" ||
		strings.HasPrefix(path, "~/") && filepath.IsLocal(path[2:])
}

func catalogList(items []string, limit int, valid func(string) bool) bool {
	if len(items) > limit {
		return false
	}
	for _, item := range items {
		if !valid(item) {
			return false
		}
	}
	return true
}

// Go's JSON decoder accepts duplicate names and case-insensitive field matches.
// Reject both before decoding a signed document or its persistence envelope.
func decodeStrictCatalogJSON(raw []byte, target any) error {
	const invalid = "invalid Harnesses catalog JSON"
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] != '{' || !utf8.Valid(raw) {
		return errors.New(invalid)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if !catalogJSONValue(dec, 0) || dec.InputOffset() == 0 || len(bytes.TrimSpace(raw[dec.InputOffset():])) != 0 {
		return errors.New(invalid)
	}
	dec = json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(target); err != nil {
		return errors.New(invalid)
	}
	return nil
}

func catalogJSONValue(dec *json.Decoder, depth int) bool {
	if depth > 12 {
		return false
	}
	token, err := dec.Token()
	if err != nil {
		return false
	}
	switch token {
	case json.Delim('{'):
		seen := make(map[string]bool)
		for dec.More() {
			key, err := dec.Token()
			name, ok := key.(string)
			if err != nil || !ok || !catalogJSONKey(name) || seen[name] {
				return false
			}
			seen[name] = true
			if !catalogJSONValue(dec, depth+1) {
				return false
			}
		}
		token, err = dec.Token()
		return err == nil && token == json.Delim('}')
	case json.Delim('['):
		for dec.More() {
			if !catalogJSONValue(dec, depth+1) {
				return false
			}
		}
		token, err = dec.Token()
		return err == nil && token == json.Delim(']')
	default:
		return true
	}
}

// Schema field tags are lowercase ASCII. Go's typed decoder also accepts
// Unicode fold aliases such as the long s and Kelvin sign.
func catalogJSONKey(name string) bool {
	return name != "" && strings.IndexFunc(name, func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '_'
	}) < 0
}
