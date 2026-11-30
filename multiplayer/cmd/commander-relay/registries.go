package main

import (
	"fmt"

	"agentcommander.network/pilot/internal/control"
	"agentcommander.network/pilot/internal/dispatch"
	"agentcommander.network/pilot/internal/identity"
	"agentcommander.network/pilot/internal/registry"
)

// relayEntries are the implementations compiled into this relay, per point.
type relayEntries struct {
	selection []registry.Entry[control.Selection]
	transport []registry.Entry[func() control.Transport]
	delivery  []registry.Entry[dispatch.Delivery]
	identity  []registry.Entry[identity.Provider]
}

func builtinRelayEntries() relayEntries {
	return relayEntries{
		selection: control.Selections(),
		transport: control.Transports(),
		delivery:  dispatch.Deliveries(),
		identity:  identity.Providers(),
	}
}

// relayChoice holds the implementation selected at each point.
type relayChoice struct {
	selection control.Selection
	transport control.Transport
	delivery  dispatch.Delivery
	identity  identity.Provider
}

// chooseRelay checks every point before the relay opens anything: a repeated
// name or an implementation for another contract version stops startup. It
// then selects each point's default implementation.
func chooseRelay(e relayEntries) (relayChoice, error) {
	var c relayChoice
	selection, err := registry.New("relay.selection", control.SelectionVersion, e.selection...)
	if err != nil {
		return c, err
	}
	transport, err := registry.New("relay.transport", control.TransportVersion, e.transport...)
	if err != nil {
		return c, err
	}
	delivery, err := registry.New("relay.delivery", dispatch.DeliveryVersion, e.delivery...)
	if err != nil {
		return c, err
	}
	provider, err := registry.New("relay.identity", identity.ProviderVersion, e.identity...)
	if err != nil {
		return c, err
	}
	if c.selection, err = selection.Lookup(control.DefaultSelection); err != nil {
		return c, err
	}
	newTransport, err := transport.Lookup(control.DefaultTransport)
	if err != nil {
		return c, err
	}
	if c.delivery, err = delivery.Lookup(dispatch.DefaultDelivery); err != nil {
		return c, err
	}
	if c.identity, err = provider.Lookup(identity.DefaultProvider); err != nil {
		return c, err
	}
	if newTransport != nil {
		c.transport = newTransport()
	}
	if c.selection == nil || c.transport == nil || c.delivery == nil || c.identity == nil {
		return relayChoice{}, fmt.Errorf("%w: a relay point has no implementation", registry.ErrInvalid)
	}
	return c, nil
}
