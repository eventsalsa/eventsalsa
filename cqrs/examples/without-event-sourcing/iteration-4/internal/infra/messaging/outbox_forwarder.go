package messaging

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/ThreeDotsLabs/watermill/message"

	infrapersistence "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/infra/persistence"
)

// OutboxForwarder relays committed outbox rows into Watermill topics (Forwarder pattern).
type OutboxForwarder struct {
	db           *infrapersistence.MemoryDB
	pub          message.Publisher
	pollInterval time.Duration
	batchSize    int
}

// NewOutboxForwarder constructs a relay draining MemoryDB outbox rows to pub.
func NewOutboxForwarder(
	db *infrapersistence.MemoryDB,
	pub message.Publisher,
	pollInterval time.Duration,
) (*OutboxForwarder, error) {
	if db == nil {
		return nil, errors.New("messaging: db cannot be nil")
	}
	if pub == nil {
		return nil, errors.New("messaging: publisher cannot be nil")
	}
	if pollInterval <= 0 {
		pollInterval = 15 * time.Millisecond
	}
	return &OutboxForwarder{
		db:           db,
		pub:          pub,
		pollInterval: pollInterval,
		batchSize:    64,
	}, nil
}

// RelayOnce publishes one batch of pending outbox records and marks published rows on success.
func (f *OutboxForwarder) RelayOnce(ctx context.Context) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	pending := f.db.PendingOutbox(f.batchSize)
	if len(pending) == 0 {
		return 0, nil
	}

	publishedIDs := make([]string, 0, len(pending))
	for i := range pending {
		rec := pending[i]
		msg := message.NewMessage(rec.ID, slices.Clone(rec.Payload))
		msg.Metadata.Set(HeaderEventID, rec.ID)
		msg.Metadata.Set(HeaderEventName, rec.EventName)
		msg.Metadata.Set(HeaderOrderID, rec.OrderID)
		msg.Metadata.Set(HeaderPartitionKey, rec.OrderID)
		InjectObservability(msg, rec.TraceID, rec.CausationID)

		if err := f.pub.Publish(rec.Topic, msg); err != nil {
			f.db.MarkOutboxPublished(publishedIDs...)
			return len(publishedIDs), err
		}
		publishedIDs = append(publishedIDs, rec.ID)
	}
	f.db.MarkOutboxPublished(publishedIDs...)
	return len(publishedIDs), nil
}

// Run polls and forwards pending outbox records until ctx is canceled.
func (f *OutboxForwarder) Run(ctx context.Context) error {
	ticker := time.NewTicker(f.pollInterval)
	defer ticker.Stop()

	for {
		if _, err := f.RelayOnce(ctx); err != nil && ctx.Err() == nil {
			return err
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}
