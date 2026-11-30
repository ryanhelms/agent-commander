package dispatch

import (
	"context"

	"agentcommander.network/pilot/internal/registry"
	"github.com/nats-io/nats.go"
)

// DeliveryVersion is the contract version of the durable delivery point.
const DeliveryVersion = 1

// DefaultDelivery names the JetStream delivery, the only built-in.
const DefaultDelivery = "jetstream"

// Delivery publishes durable child IDs and wakes the edge that holds each
// recipient's lease until ctx ends. ready runs once the edge can deliver.
type Delivery func(ctx context.Context, nc *nats.Conn, store Store, edge string, replicas int, ready func()) error

// Deliveries lists the built-in durable deliveries.
func Deliveries() []registry.Entry[Delivery] {
	return []registry.Entry[Delivery]{{Name: DefaultDelivery, Version: DeliveryVersion, Impl: Run}}
}
