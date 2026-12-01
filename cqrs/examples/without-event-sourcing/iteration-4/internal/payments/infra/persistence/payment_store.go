package persistence

import (
	"context"
	"sync"

	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/messaging"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/payments/domain"
	cqrspersistence "eventsalsa.dev/cqrs/persistence"
)

type storedPayment struct {
	payment domain.Payment
	version int64
}

// PaymentStore persists folded Payment state alongside Payments' own transactional outbox log.
type PaymentStore struct {
	payments map[string]storedPayment
	outbox   messaging.OutboxTable
	mu       sync.RWMutex
}

// NewPaymentStore constructs an isolated PaymentStore.
func NewPaymentStore() *PaymentStore {
	return &PaymentStore{
		payments: make(map[string]storedPayment),
	}
}

// Load retrieves stored Payment state and version, returning cqrspersistence.ErrNotFound when absent.
func (s *PaymentStore) Load(_ context.Context, orderID string) (domain.Payment, int64, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	rec, ok := s.payments[orderID]
	if !ok {
		return domain.Payment{}, 0, cqrspersistence.ErrNotFound
	}
	return rec.payment, rec.version, nil
}

// SaveWithOutbox commits Payment state and outbox entries under one atomic lock.
func (s *PaymentStore) SaveWithOutbox(
	_ context.Context,
	orderID string,
	expectedVersion int64,
	payment domain.Payment,
	records []messaging.OutboxRecord,
) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	rec, exists := s.payments[orderID]
	if expectedVersion == 0 && exists {
		return cqrspersistence.ErrConcurrencyConflict
	}
	if expectedVersion > 0 && (!exists || rec.version != expectedVersion) {
		return cqrspersistence.ErrConcurrencyConflict
	}

	s.payments[orderID] = storedPayment{
		payment: payment,
		version: expectedVersion + 1,
	}
	s.outbox.Append(records)
	return nil
}

// PendingOutbox returns up to limit unpublished outbox entries committed by Payments.
func (s *PaymentStore) PendingOutbox(limit int) []messaging.OutboxRecord {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.outbox.Pending(limit)
}

// MarkOutboxPublished acknowledges relayed Payments outbox entries.
func (s *PaymentStore) MarkOutboxPublished(ids ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.outbox.MarkPublished(ids...)
}

// OutboxStats returns total and pending outbox counts for assertions.
func (s *PaymentStore) OutboxStats() (total, pending int) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.outbox.Stats()
}
