package service

import (
	"encoding/json"
	"errors"
	"strings"

	"agentcommander.network/hostkit/argumentdigest"
	"agentcommander/internal/pluginstate"
)

// validateWorkspaceMigrationDocument is a reject-only preflight for a captured
// section file. It neither establishes provenance nor authorizes a migration.
// Runtime Get keeps its existing, more permissive decoding behavior.
func validateWorkspaceMigrationDocument(raw []byte) (workspaceDocument, error) {
	var result workspaceDocument
	invalid := errors.New("workspace section cannot be validated for migration")
	if err := argumentdigest.ValidateMigrationObject(raw); err != nil {
		return result, invalid
	}
	var value json.RawMessage
	if err := scanLegacyTypedObject(raw, argumentdigest.MigrationObjectMaxInput, func(key string, member json.RawMessage) error {
		if strings.EqualFold(key, "value") {
			value = member
		}
		return nil
	}); err != nil {
		return result, invalid
	}
	var personal json.RawMessage
	if err := scanLegacyTypedObject(value, pluginstate.MaxValueBytes, func(key string, member json.RawMessage) error {
		if strings.EqualFold(key, "personal_workspace") {
			personal = member
		}
		return nil
	}); err != nil {
		return result, invalid
	}
	if err := scanLegacyTypedObject(personal, pluginstate.MaxValueBytes, nil); err != nil {
		return result, invalid
	}
	handle, err := pluginstate.Open("").Register("commander.workspaces", workspaceSection())
	if err != nil {
		return result, invalid
	}
	checked, _, err := handle.ValidateDocument("", raw)
	if err != nil || json.Unmarshal(checked, &result) != nil {
		return workspaceDocument{}, invalid
	}
	return result, nil
}
