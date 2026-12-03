package service

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"

	"agentcommander.network/hostkit/argumentdigest"
)

const (
	LegacyCrossReferencesResolved     = "references-resolved"
	LegacyCrossReferencesLegacy       = "legacy-unresolved"
	LegacyCrossReferencesInconsistent = "inconsistent"
	legacyReferenceMaxRecords         = 8192
	legacyReferenceMaxKeys            = 16384
	legacyReferenceMaxKeyBytes        = 128
	legacyReferenceMaxIdentityBytes   = 4096
)

var errLegacyReferenceUnavailable = errors.New("legacy references cannot be classified")

type legacyReferenceBudget struct{ records, keys int }

// classifyLegacyReferences checks only project/run IDs and their references
// in captured bytes under the current Personal-only model. It does not check
// worker/receipt references, path identity, grants, freshness or authority.
func classifyLegacyReferences(core []byte, workspace *workspaceDocument) string {
	if workspace == nil || workspace.Personal == nil || workspace.Personal.ID == "" {
		return LegacyCrossReferencesUnavailable
	}
	budget := &legacyReferenceBudget{}
	var projects, runs json.RawMessage
	if err := budget.scan(core, func(key string, value json.RawMessage) error {
		switch {
		case strings.EqualFold(key, "projects"):
			projects = value
		case strings.EqualFold(key, "runs"):
			runs = value
		}
		return nil
	}); err != nil {
		return LegacyCrossReferencesUnavailable
	}
	projectIDs, runIDs := map[string]bool{}, map[string]bool{}
	var runProjects []string
	legacy, inconsistent := false, false
	if err := budget.eachRecord(projects, func(raw json.RawMessage) error {
		var id, workspaceID string
		if err := budget.scan(raw, func(key string, value json.RawMessage) error {
			switch {
			case strings.EqualFold(key, "id"):
				return parseLegacyReferenceID(value, &id)
			case strings.EqualFold(key, "workspace_id"):
				return parseLegacyReferenceID(value, &workspaceID)
			}
			return nil
		}); err != nil {
			return err
		}
		if id == "" {
			legacy = true
		} else {
			if projectIDs[id] {
				inconsistent = true
			}
			projectIDs[id] = true
		}
		if workspaceID == "" {
			legacy = true
		} else if workspaceID != workspace.Personal.ID {
			inconsistent = true
		}
		return nil
	}); err != nil {
		return LegacyCrossReferencesUnavailable
	}
	if err := budget.eachRecord(runs, func(raw json.RawMessage) error {
		var id, projectID string
		if err := budget.scan(raw, func(key string, value json.RawMessage) error {
			switch {
			case strings.EqualFold(key, "id"):
				return parseLegacyReferenceID(value, &id)
			case strings.EqualFold(key, "project_id"):
				return parseLegacyReferenceID(value, &projectID)
			}
			return nil
		}); err != nil {
			return err
		}
		if id == "" {
			legacy = true
		} else {
			if runIDs[id] {
				inconsistent = true
			}
			runIDs[id] = true
		}
		if projectID == "" {
			legacy = true
		} else {
			runProjects = append(runProjects, projectID)
		}
		return nil
	}); err != nil {
		return LegacyCrossReferencesUnavailable
	}
	for _, id := range runProjects {
		if !projectIDs[id] {
			inconsistent = true
		}
	}
	for id := range workspace.WorkspaceRoots {
		if id != workspace.Personal.ID {
			inconsistent = true
		}
	}
	for id := range workspace.ProjectRoots {
		if !projectIDs[id] {
			inconsistent = true
		}
	}
	if inconsistent {
		return LegacyCrossReferencesInconsistent
	}
	if legacy {
		return LegacyCrossReferencesLegacy
	}
	return LegacyCrossReferencesResolved
}

func (b *legacyReferenceBudget) scan(raw []byte, visit func(string, json.RawMessage) error) error {
	return scanLegacyTypedObjectLimited(raw, serviceStateMigrationLimit, legacyReferenceMaxKeyBytes, func(key string, value json.RawMessage) error {
		b.keys++
		if b.keys > legacyReferenceMaxKeys {
			return errLegacyReferenceUnavailable
		}
		return visit(key, value)
	})
}

func (b *legacyReferenceBudget) eachRecord(raw []byte, visit func(json.RawMessage) error) error {
	if len(raw) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	open, err := decoder.Token()
	if err != nil || open != json.Delim('[') {
		return errLegacyReferenceUnavailable
	}
	for decoder.More() {
		b.records++
		if b.records > legacyReferenceMaxRecords {
			return errLegacyReferenceUnavailable
		}
		var record json.RawMessage
		if err := decoder.Decode(&record); err != nil {
			return errLegacyReferenceUnavailable
		}
		if err := visit(record); err != nil {
			return err
		}
	}
	if end, err := decoder.Token(); err != nil || end != json.Delim(']') {
		return errLegacyReferenceUnavailable
	}
	if _, err := decoder.Token(); err != io.EOF {
		return errLegacyReferenceUnavailable
	}
	return nil
}

func parseLegacyReferenceID(raw json.RawMessage, dest *string) error {
	if len(raw) == 0 || len(raw) > legacyReferenceMaxIdentityBytes || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return errLegacyReferenceUnavailable
	}
	wrapped := make([]byte, 0, len(raw)+6)
	wrapped = append(wrapped, []byte(`{"x":`)...)
	wrapped = append(wrapped, raw...)
	wrapped = append(wrapped, '}')
	if err := argumentdigest.ValidateMigrationObject(wrapped); err != nil {
		return errLegacyReferenceUnavailable
	}
	if err := json.Unmarshal(raw, dest); err != nil {
		return errLegacyReferenceUnavailable
	}
	return nil
}
