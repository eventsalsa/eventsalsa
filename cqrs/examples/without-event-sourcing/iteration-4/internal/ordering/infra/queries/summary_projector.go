package queries

import (
	"encoding/json"
	"errors"
	"fmt"

	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/messaging"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/domain"
)

// SummaryProjector updates Ordering's read model from internal domain events.
type SummaryProjector struct {
	store *SummaryStore
}

// NewSummaryProjector constructs an async CQRS read-model projector backed by store.
func NewSummaryProjector(store *SummaryStore) (*SummaryProjector, error) {
	if store == nil {
		return nil, errors.New("ordering queries: summary store cannot be nil")
	}
	return &SummaryProjector{store: store}, nil
}

// Apply decodes one internal ordering domain event and updates the read model.
func (p *SummaryProjector) Apply(eventType string, payload []byte) error {
	switch eventType {
	case "OrderPlaced":
		var ev domain.OrderPlaced
		if err := json.Unmarshal(payload, &ev); err != nil {
			return messaging.Permanent(fmt.Errorf("decode OrderPlaced: %w", err))
		}
		p.store.ProjectPlaced(ev)
	case "OrderConfirmed":
		var ev domain.OrderConfirmed
		if err := json.Unmarshal(payload, &ev); err != nil {
			return messaging.Permanent(fmt.Errorf("decode OrderConfirmed: %w", err))
		}
		p.store.ProjectConfirmed(ev)
	case "OrderCanceled":
		var ev domain.OrderCanceled
		if err := json.Unmarshal(payload, &ev); err != nil {
			return messaging.Permanent(fmt.Errorf("decode OrderCanceled: %w", err))
		}
		p.store.ProjectCanceled(ev)
	}
	return nil
}
