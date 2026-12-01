package messaging

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"
	"uuid"

	"github.com/ThreeDotsLabs/watermill/message"

	"eventsalsa.dev/cqrs"
)

// OutboxRecord represents one committed outbox entry waiting for broker relay.
type OutboxRecord struct {
	ID          string
	Topic       string
	EventType   string
	AggregateID string
	TraceID     string
	CausationID string
	Payload     []byte
	Published   bool
}

// NewOutboxRecord stamps causal observability from ctx onto a new unpublished OutboxRecord.
func NewOutboxRecord(
	ctx context.Context,
	topic, eventType, aggregateID string,
	payload []byte,
) OutboxRecord {
	obs, _ := cqrs.ObservabilityFromContext(ctx)
	causationID := obs.CommandID
	if causationID == "" {
		causationID = obs.CausationID
	}
	return OutboxRecord{
		ID:          uuid.New().String(),
		Topic:       topic,
		EventType:   eventType,
		AggregateID: aggregateID,
		TraceID:     obs.TraceID,
		CausationID: causationID,
		Payload:     slices.Clone(payload),
	}
}

// OutboxStore exposes outbox batch retrieval and acknowledgement for one module database.
type OutboxStore interface {
	PendingOutbox(limit int) []OutboxRecord
	MarkOutboxPublished(ids ...string)
}

// OutboxTable holds ordered outbox rows managed inside a module's persistence lock.
type OutboxTable struct {
	records []OutboxRecord
}

// Append stores cloned records in commit order; callers must hold the owning store lock.
func (t *OutboxTable) Append(records []OutboxRecord) {
	for i := range records {
		rec := records[i]
		rec.Payload = slices.Clone(rec.Payload)
		t.records = append(t.records, rec)
	}
}

// Pending returns up to limit unpublished cloned records; callers must hold the owning store lock.
func (t *OutboxTable) Pending(limit int) []OutboxRecord {
	var out []OutboxRecord
	for i := range t.records {
		if t.records[i].Published {
			continue
		}
		rec := t.records[i]
		rec.Payload = slices.Clone(rec.Payload)
		out = append(out, rec)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out
}

// MarkPublished marks matching outbox IDs as published; callers must hold the owning store lock.
func (t *OutboxTable) MarkPublished(ids ...string) {
	if len(ids) == 0 {
		return
	}
	done := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		done[id] = struct{}{}
	}
	for i := range t.records {
		if _, ok := done[t.records[i].ID]; ok {
			t.records[i].Published = true
		}
	}
}

// Stats returns total recorded and pending row counts; callers must hold the owning store lock.
func (t *OutboxTable) Stats() (total, pending int) {
	total = len(t.records)
	for i := range t.records {
		if !t.records[i].Published {
			pending++
		}
	}
	return total, pending
}

// OutboxForwarder relays committed outbox rows from a module store onto Watermill topics.
type OutboxForwarder struct {
	store        OutboxStore
	pub          message.Publisher
	pollInterval time.Duration
	batchSize    int
	mu           sync.Mutex
}

// NewOutboxForwarder constructs a relay draining committed outbox rows into pub.
func NewOutboxForwarder(
	store OutboxStore,
	pub message.Publisher,
	pollInterval time.Duration,
) (*OutboxForwarder, error) {
	if store == nil {
		return nil, errors.New("messaging: outbox store cannot be nil")
	}
	if pub == nil {
		return nil, errors.New("messaging: publisher cannot be nil")
	}
	if pollInterval <= 0 {
		pollInterval = 10 * time.Millisecond
	}
	return &OutboxForwarder{
		store:        store,
		pub:          pub,
		pollInterval: pollInterval,
		batchSize:    64,
	}, nil
}

// RelayOnce publishes one pending batch of outbox entries and marks published IDs on success.
func (f *OutboxForwarder) RelayOnce(ctx context.Context) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	pending := f.store.PendingOutbox(f.batchSize)
	if len(pending) == 0 {
		return 0, nil
	}

	publishedIDs := make([]string, 0, len(pending))
	for i := range pending {
		rec := pending[i]
		msg := message.NewMessage(rec.ID, slices.Clone(rec.Payload))
		msg.Metadata.Set(HeaderEventID, rec.ID)
		msg.Metadata.Set(HeaderEventType, rec.EventType)
		msg.Metadata.Set(HeaderAggregateID, rec.AggregateID)
		msg.Metadata.Set(HeaderPartitionKey, rec.AggregateID)
		InjectObservability(msg, rec.TraceID, rec.CausationID)

		if err := f.pub.Publish(rec.Topic, msg); err != nil {
			f.store.MarkOutboxPublished(publishedIDs...)
			return len(publishedIDs), err
		}
		publishedIDs = append(publishedIDs, rec.ID)
	}
	f.store.MarkOutboxPublished(publishedIDs...)
	return len(publishedIDs), nil
}

// Run polls and relays pending outbox records until ctx is canceled.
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
