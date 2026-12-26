package main

import (
	"context"
	"fmt"
	"io"

	"github.com/jackc/pgx/v5"

	"eventsalsa.dev/store"
	v1 "eventsalsa.dev/store/examples/eventmap-codegen/domain/user/events/v1"
	v2 "eventsalsa.dev/store/examples/eventmap-codegen/domain/user/events/v2"
	"eventsalsa.dev/store/examples/eventmap-codegen/infra/persistence"
)

// UserProjection demonstrates decoding persisted events with a configured
// persistence.Decoder so UserRegistered v1 events are upcasted to v2 before handling.
type UserProjection struct {
	decoder         *persistence.Decoder
	out             io.Writer
	registeredCount int
	emailChanges    int
	deletedCount    int
}

// NewUserProjection returns a projection backed by decoder.
func NewUserProjection(decoder *persistence.Decoder, out io.Writer) *UserProjection {
	return &UserProjection{
		decoder: decoder,
		out:     out,
	}
}

func (p *UserProjection) Name() string {
	return "user_projection_example"
}

// Handle decodes event via the configured upcasting Decoder and updates counters.
//
//nolint:gocritic // hugeParam: matches store.PersistedEvent value contract
func (p *UserProjection) Handle(_ context.Context, _ pgx.Tx, event store.PersistedEvent) error {
	domainEvent, err := persistence.DecodeWith[any](p.decoder, event)
	if err != nil {
		return fmt.Errorf("decode event %s v%d: %w", event.EventType, event.EventVersion, err)
	}

	switch e := domainEvent.(type) {
	case v2.UserRegistered:
		p.registeredCount++
		_, _ = fmt.Fprintf(p.out, "  [v2] UserRegistered: %s (%s) country=%s (total=%d)\n",
			e.Name, e.Email, e.Country, p.registeredCount)
	case v1.UserEmailChanged:
		p.emailChanges++
		_, _ = fmt.Fprintf(p.out, "  [v1] UserEmailChanged: %s -> %s (total=%d)\n",
			e.OldEmail, e.NewEmail, p.emailChanges)
	case v1.UserDeleted:
		p.deletedCount++
		_, _ = fmt.Fprintf(p.out, "  [v1] UserDeleted: reason=%s (total=%d)\n",
			e.Reason, p.deletedCount)
	default:
		return fmt.Errorf("unexpected domain event type %T", e)
	}

	return nil
}

// Stats returns the current projection counters.
func (p *UserProjection) Stats() string {
	return fmt.Sprintf("Registrations: %d, Email Changes: %d, Deletions: %d",
		p.registeredCount, p.emailChanges, p.deletedCount)
}
