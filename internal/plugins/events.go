package plugins

import (
	"context"
	"fmt"
	"slices"
	"strings"

	pluginapi "agentcommander/plugin-api"
)

// MethodEvent delivers one event to a subscribed plugin, host to plugin, as a
// notification with a pluginapi.EventMessage.
const MethodEvent = "agentcommander/event"

// topicMatches reports whether a topic or ".*" prefix pattern matches a topic,
// as the event bus matches them: "run.*" matches "run.closed", not "run".
func topicMatches(pattern, topic string) bool {
	if prefix, ok := strings.CutSuffix(pattern, "*"); ok {
		return strings.HasPrefix(topic, prefix)
	}
	return pattern == topic
}

// patternCovers reports whether every topic inner matches is one outer
// matches too.
func patternCovers(outer, inner string) bool {
	if prefix, ok := strings.CutSuffix(outer, "*"); ok {
		return strings.HasPrefix(inner, prefix)
	}
	return outer == inner
}

// checkEvents refuses a subscription that no capabilities.events pattern
// covers, or one with no process to receive it.
func checkEvents(m pluginapi.ManifestV2) error {
	var capabilities []string
	if m.Capabilities != nil {
		capabilities = m.Capabilities.Events
	}
	for _, event := range m.Contributes.Events {
		if event.Direction != pluginapi.EventDirectionSubscribe {
			continue
		}
		if m.Runtime == nil {
			return fmt.Errorf("event subscription %q needs a runtime to receive it", event.Topic)
		}
		if !slices.ContainsFunc(capabilities, func(c string) bool { return patternCovers(c, event.Topic) }) {
			return fmt.Errorf("event subscription %q: declare a capabilities.events pattern that covers it", event.Topic)
		}
	}
	return nil
}

// consentedEvents lists the record's capabilities.events patterns that the
// person consented to.
func (r Record) consentedEvents() []string {
	var out []string
	consented := r.Consented()
	if r.Capabilities != nil {
		for _, pattern := range r.Capabilities.Events {
			if slices.Contains(consented, ConsentItem{Kind: ConsentEvents, Value: pattern}) {
				out = append(out, pattern)
			}
		}
	}
	return out
}

// Subscriptions lists the topic patterns the host subscribes to for the
// plugin: each contributes.events subscription that a consented capability
// covers, leaving out one another already covers. It is empty for a plugin
// with no process.
func (r Record) Subscriptions() []string {
	if len(r.Command) == 0 || r.Contributes == nil {
		return nil
	}
	allowed := r.consentedEvents()
	var patterns []string
	for _, event := range r.Contributes.Events {
		if event.Direction != pluginapi.EventDirectionSubscribe || slices.Contains(patterns, event.Topic) {
			continue
		}
		if slices.ContainsFunc(allowed, func(c string) bool { return patternCovers(c, event.Topic) }) {
			patterns = append(patterns, event.Topic)
		}
	}
	return slices.DeleteFunc(slices.Clone(patterns), func(p string) bool {
		return slices.ContainsFunc(patterns, func(q string) bool { return q != p && patternCovers(q, p) })
	})
}

// Receiver returns the check the host applies to every event before it
// reaches the plugin: a subscription and a consented capabilities.events
// pattern both match the topic. It reads nothing after it is built, so an
// event bus may call it under its own lock.
func (r Record) Receiver() func(topic string) bool {
	subscriptions, allowed := r.Subscriptions(), r.consentedEvents()
	return func(topic string) bool {
		match := func(p string) bool { return topicMatches(p, topic) }
		return slices.ContainsFunc(subscriptions, match) && slices.ContainsFunc(allowed, match)
	}
}

// DeliverEvent sends one event to the plugin with agentcommander/event,
// starting its process if it is not running. The caller has checked the
// topic with the record's Receiver and removed any payload.
func (h *Host) DeliverEvent(ctx context.Context, record Record, topic string) error {
	sup := h.pages(record)
	if sup == nil || len(record.Command) == 0 {
		return ErrPageNotBound
	}
	if _, _, err := sup.get(ctx); err != nil {
		return err
	}
	sup.notify(MethodEvent, pluginapi.EventMessage{Topic: topic})
	return nil
}
