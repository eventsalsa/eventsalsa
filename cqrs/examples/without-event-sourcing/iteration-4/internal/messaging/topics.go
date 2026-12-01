// Package messaging provides shared Watermill transport helpers, causal metadata propagation,
// transactional outbox forwarding, and the unified Router without importing bounded-context schemas.
package messaging

// Topic names used across bounded contexts in this modular monolith.
const (
	TopicOrderingDomainEvents = "ordering.domain.events"
	TopicOrderingEvents       = "ordering.events.v1"
	TopicPaymentsEvents       = "payments.events.v1"
	TopicPoison               = "eventsalsa.poison"
)

// Metadata header keys carrying event identity, lineage, and stream partition keys.
const (
	HeaderEventID      = "eventsalsa_event_id"
	HeaderEventType    = "eventsalsa_event_type"
	HeaderAggregateID  = "eventsalsa_aggregate_id"
	HeaderPartitionKey = "eventsalsa_partition_key"
	HeaderTraceID      = "eventsalsa_trace_id"
	HeaderCausationID  = "eventsalsa_causation_id"
)
