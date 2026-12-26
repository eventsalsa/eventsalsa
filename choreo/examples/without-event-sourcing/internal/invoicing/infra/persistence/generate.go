// Package persistence implements state-based PostgreSQL storage, encrypted outbox serialization,
// and inline read-model projections for the invoicing bounded context.
package persistence

//go:generate go run eventsalsa.dev/store/cmd/eventmap-gen -input ../../domain/events -output . -package persistence -custom InvoiceIssued.v1.CustomerEmail,InvoiceIssued.v1.TaxID
