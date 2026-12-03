package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"

	"agentcommander.network/hostkit/argumentdigest"
)

var errUnverifiedListFilter = errors.New("Commander returned a list that could not be verified for the requested filter")

// validateScopedListResponse requires the service to acknowledge the selector
// and refuses to print entries outside it. Older services can ignore query
// parameters entirely. This does not authenticate the service or prove that a
// response is complete.
func validateScopedListResponse(raw json.RawMessage, collection, selector, expected string) error {
	if err := argumentdigest.ValidateMigrationObject(raw); err != nil {
		return errUnverifiedListFilter
	}
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(raw, &envelope); err != nil || !onlyCanonicalKey(envelope, collection) || !onlyCanonicalKey(envelope, "applied_filter") {
		return errUnverifiedListFilter
	}
	var applied map[string]json.RawMessage
	if err := json.Unmarshal(envelope["applied_filter"], &applied); err != nil || len(applied) != 1 || !onlyCanonicalKey(applied, selector) {
		return errUnverifiedListFilter
	}
	var acknowledged string
	if err := json.Unmarshal(applied[selector], &acknowledged); err != nil || acknowledged != expected {
		return errUnverifiedListFilter
	}
	itemsRaw := bytes.TrimSpace(envelope[collection])
	if len(itemsRaw) == 0 || itemsRaw[0] != '[' {
		return errUnverifiedListFilter
	}
	var items []json.RawMessage
	if err := json.Unmarshal(itemsRaw, &items); err != nil {
		return errUnverifiedListFilter
	}
	for _, item := range items {
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(item, &fields); err != nil || fields == nil || !onlyCanonicalKey(fields, selector) {
			return errUnverifiedListFilter
		}
		var actual string
		if err := json.Unmarshal(fields[selector], &actual); err != nil || actual != expected {
			return errUnverifiedListFilter
		}
	}
	return nil
}

// Maps preserve case-distinct keys; reject aliases so the checked field is the
// only spelling of the selector or collection shown in the original result.
func onlyCanonicalKey(fields map[string]json.RawMessage, name string) bool {
	if _, ok := fields[name]; !ok {
		return false
	}
	for key := range fields {
		if key != name && strings.EqualFold(key, name) {
			return false
		}
	}
	return true
}
