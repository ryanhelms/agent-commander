package plugins

import (
	"slices"
	"strings"
	"time"

	pluginapi "agentcommander/plugin-api"
)

// Consent kinds. The manifest's capabilities give network, events and ui.
// A shipped program and each allowed environment variable widen
// trust as much, so an update that adds a process or reads a new variable asks
// again too.
const (
	ConsentNetwork = "network"
	ConsentEvents  = "events"
	ConsentUI      = "ui"
	ConsentEnv     = "env"
	ConsentProcess = "process"
)

// ConsentItem is one thing a person consents to before a plugin runs, such as
// {"kind": "network", "value": "*.atlassian.net"} or {"kind": "process"}.
type ConsentItem struct {
	Kind  string `json:"kind"`
	Value string `json:"value,omitempty"`
}

// Consent records what the person consented to for the installed version.
// A record without it was installed from a local folder before consent was
// recorded; installing it was the consent to what it declares.
type Consent struct {
	Capabilities []ConsentItem `json:"capabilities"`
	// KeyFingerprint is the publisher key the person trusted, for a release.
	KeyFingerprint string    `json:"key_fingerprint,omitempty"`
	At             time.Time `json:"at"`
}

// consentItems lists what a manifest asks for, in a stable order.
func consentItems(caps *pluginapi.ManifestV2Capabilities, runtime bool, env []string) []ConsentItem {
	items := []ConsentItem{}
	if runtime {
		items = append(items, ConsentItem{Kind: ConsentProcess})
	}
	for _, name := range env {
		items = append(items, ConsentItem{Kind: ConsentEnv, Value: name})
	}
	if caps != nil {
		for _, host := range caps.Network {
			items = append(items, ConsentItem{Kind: ConsentNetwork, Value: host})
		}
		for _, topic := range caps.Events {
			items = append(items, ConsentItem{Kind: ConsentEvents, Value: topic})
		}
		for _, ui := range caps.UI {
			items = append(items, ConsentItem{Kind: ConsentUI, Value: string(ui)})
		}
		items = append(items, hookItems(caps)...)
	}
	return sortItems(items)
}

func sortItems(items []ConsentItem) []ConsentItem {
	slices.SortFunc(items, func(a, b ConsentItem) int {
		if c := strings.Compare(a.Kind, b.Kind); c != 0 {
			return c
		}
		return strings.Compare(a.Value, b.Value)
	})
	return slices.Compact(items)
}

// ManifestConsent lists what a manifest asks the person to consent to.
func ManifestConsent(m pluginapi.ManifestV2) []ConsentItem {
	var env []string
	if m.Runtime != nil {
		env = m.Runtime.EnvAllow
	}
	return sortItems(append(append(consentItems(m.Capabilities, m.Runtime != nil || shipsProgram(m.Contributes), env), requiresItems(m.Requires)...), writeItems(m.Contributes)...))
}

// shipsProgram reports a contribution Commander runs even without a runtime.
func shipsProgram(c *pluginapi.ManifestV2Contributes) bool {
	if c == nil {
		return false
	}
	for _, policy := range systemExtensionPolicies {
		if policy.runsProgram && len(c.Extensions[policy.point]) > 0 {
			return true
		}
	}
	return false
}

// Consented lists what the person consented to for this record.
func (r Record) Consented() []ConsentItem {
	if r.Consent != nil {
		return sortItems(slices.Clone(r.Consent.Capabilities))
	}
	return sortItems(append(append(consentItems(r.Capabilities, len(r.Command) > 0 || shipsProgram(r.Contributes), r.EnvAllow), requiresItems(r.Requires)...), writeItems(r.Contributes)...))
}

// addedItems returns the items in next that consented does not hold.
func addedItems(consented, next []ConsentItem) []ConsentItem {
	added := []ConsentItem{}
	for _, item := range next {
		if !slices.Contains(consented, item) {
			added = append(added, item)
		}
	}
	return added
}
