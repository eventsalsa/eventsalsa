package persistence

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"

	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/messaging"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/domain"
	cqrspersistence "eventsalsa.dev/cqrs/persistence"
)

// ErrTransientWrite simulates a retryable storage failure on initial persistence.
var ErrTransientWrite = errors.New("ordering persistence: transient storage conflict")

type storedOrder struct {
	order   domain.Order
	version int64
}

// OrderStore persists folded Order state alongside an isolated transactional outbox log.
type OrderStore struct {
	orders        map[string]storedOrder
	outbox        messaging.OutboxTable
	mu            sync.RWMutex
	failFirstSave atomic.Bool
}

// NewOrderStore constructs an empty OrderStore (optionally injecting one initial transient write error).
func NewOrderStore(simulateTransientFault bool) *OrderStore {
	s := &OrderStore{
		orders: make(map[string]storedOrder),
	}
	s.failFirstSave.Store(simulateTransientFault)
	return s
}

// Load retrieves stored Order decision state and version, returning cqrspersistence.ErrNotFound when absent.
func (s *OrderStore) Load(_ context.Context, orderID string) (domain.Order, int64, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	rec, ok := s.orders[orderID]
	if !ok {
		return domain.Order{}, 0, cqrspersistence.ErrNotFound
	}
	return rec.order, rec.version, nil
}

// SaveWithOutbox commits folded Order state and transactional outbox entries under one atomic lock.
func (s *OrderStore) SaveWithOutbox(
	_ context.Context,
	orderID string,
	expectedVersion int64,
	order domain.Order,
	records []messaging.OutboxRecord,
) error {
	if s.failFirstSave.CompareAndSwap(true, false) {
		return ErrTransientWrite
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	rec, exists := s.orders[orderID]
	if expectedVersion == 0 && exists {
		return cqrspersistence.ErrConcurrencyConflict
	}
	if expectedVersion > 0 && (!exists || rec.version != expectedVersion) {
		return cqrspersistence.ErrConcurrencyConflict
	}

	s.orders[orderID] = storedOrder{
		order:   order,
		version: expectedVersion + 1,
	}
	s.outbox.Append(records)
	return nil
}

// PendingOutbox returns up to limit unpublished outbox entries committed by Ordering.
func (s *OrderStore) PendingOutbox(limit int) []messaging.OutboxRecord {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.outbox.Pending(limit)
}

// MarkOutboxPublished acknowledges relayed Ordering outbox entries.
func (s *OrderStore) MarkOutboxPublished(ids ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.outbox.MarkPublished(ids...)
}

// OutboxStats returns total and pending outbox entry counts for assertions.
func (s *OrderStore) OutboxStats() (total, pending int) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.outbox.Stats()
}
