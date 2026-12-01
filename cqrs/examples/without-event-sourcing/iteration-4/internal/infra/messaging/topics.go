// Package messaging wires the transactional outbox relay and single Watermill Router
// for asynchronous in-BC reactions and inbound/outbound integration events.
package messaging

// Watermill topics used by the Orders bounded context.
const (
	TopicDomainEvents      = "orders.domain.events"
	TopicIntegrationEvents = "orders.integration.events.v1"
	TopicPaymentsInbound   = "payments.integration.events.v1"
	TopicOrdersPoison      = "orders.poison"
)

// Metadata header keys carrying causal lineage, event identity, and stream partitioning hints.
const (
	HeaderEventID      = "eventsalsa_event_id"
	HeaderEventName    = "eventsalsa_event_name"
	HeaderOrderID      = "eventsalsa_order_id"
	HeaderPartitionKey = "eventsalsa_partition_key"
	HeaderTraceID      = "eventsalsa_trace_id"
	HeaderCausationID  = "eventsalsa_causation_id"
)
