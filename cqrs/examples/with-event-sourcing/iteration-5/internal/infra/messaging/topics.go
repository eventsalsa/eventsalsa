// Package messaging connects eventsalsa/consumer, cqrs/command, ACLs, and Watermill.
package messaging

// Topic names used by the Orders bounded context.
const (
	TopicDomainEvents      = "orders.domain.events"
	TopicIntegrationEvents = "orders.integration.events.v1"
	TopicPaymentsInbound   = "payments.integration.events.v1"
	TopicOrdersPoison      = "orders.poison"
)

// Metadata header keys carrying store identity, lineage, and partitioning hints.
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
