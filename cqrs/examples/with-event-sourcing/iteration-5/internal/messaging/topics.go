// Package messaging provides shared consumer-to-Watermill relay, envelope conversion,
// causal propagation, poison DLQ handling, and single-router infrastructure across modules.
package messaging

// Topic names used across bounded contexts in this modular monolith.
const (
	TopicOrderingDomainEvents = "ordering.domain.events"
	TopicOrderingEvents       = "ordering.events.v1"
	TopicPaymentsDomainEvents = "payments.domain.events"
	TopicPaymentsEvents       = "payments.events.v1"
	TopicPoison               = "eventsalsa.poison"
)

// Metadata header keys carrying store identity, lineage, and partition hints.
const (
	HeaderEventID        = "eventsalsa_event_id"
	HeaderStreamType     = "eventsalsa_stream_type"
	HeaderStreamID       = "eventsalsa_stream_id"
	HeaderStreamVersion  = "eventsalsa_stream_version"
	HeaderGlobalPosition = "eventsalsa_global_position"
	HeaderEventType      = "eventsalsa_event_type"
	HeaderEventVersion   = "eventsalsa_event_version"
	HeaderTransactionID  = "eventsalsa_transaction_id"
	HeaderCreatedAt      = "eventsalsa_created_at"
	HeaderTraceID        = "eventsalsa_trace_id"
	HeaderCausationID    = "eventsalsa_causation_id"
	HeaderPartitionKey   = "eventsalsa_partition_key"
	HeaderMetadata       = "eventsalsa_metadata"
	HeaderPoisonSource   = "eventsalsa_poison_source"
)
