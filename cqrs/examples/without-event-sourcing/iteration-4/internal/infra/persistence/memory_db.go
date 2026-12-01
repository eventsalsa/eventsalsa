package persistence

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"

	"eventsalsa.dev/cqrs"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/domain"
	pbqueries "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/queries"
	cqrspersistence "eventsalsa.dev/cqrs/persistence"
)

// ErrTransientWrite simulates a retryable storage fault.
var ErrTransientWrite = errors.New("transient database write conflict")

// OutboxRecord represents one pending row committed atomically alongside aggregate state.
type OutboxRecord struct {
	ID          string
	Topic       string
	EventName   string
	OrderID     string
	TraceID     string
	CausationID string
	Payload     []byte
	Published   bool
}

type storedOrder struct {
	order   domain.Order
	version int64
}

// MemoryDB simulates state-based SQL persistence implementing cqrspersistence.StateRepository[domain.Order]
// alongside a transactional outbox table committed under the same atomic write boundary.
type MemoryDB struct {
	orders        map[string]storedOrder
	customers     map[string]string
	outbox        []OutboxRecord
	mu            sync.RWMutex
	failFirstSave atomic.Bool
}

// NewMemoryDB constructs a pre-seeded in-memory state + outbox database.
func NewMemoryDB() *MemoryDB {
	db := &MemoryDB{
		orders:    make(map[string]storedOrder),
		customers: map[string]string{"cust-42": "Ada Lovelace"},
	}
	db.failFirstSave.Store(true)
	return db
}

// Load retrieves stored Order decision state and version, returning cqrspersistence.ErrNotFound when absent.
func (db *MemoryDB) Load(_ context.Context, orderID string) (domain.Order, int64, error) {
	db.mu.RLock()
	defer db.mu.RUnlock()
	rec, ok := db.orders[orderID]
	if !ok {
		return domain.Order{}, 0, cqrspersistence.ErrNotFound
	}
	return rec.order, rec.version, nil
}

// Save stores folded Order state guarded by expectedVersion OCC without extra outbox rows.
func (db *MemoryDB) Save(ctx context.Context, orderID string, expectedVersion int64, order domain.Order) error {
	return db.SaveWithOutbox(ctx, orderID, expectedVersion, order, nil)
}

// SaveWithOutbox commits folded Order state and transactional outbox rows atomically under one lock.
// If OCC validation or transient persistence fails, neither state nor outbox rows are modified.
func (db *MemoryDB) SaveWithOutbox(
	_ context.Context,
	orderID string,
	expectedVersion int64,
	order domain.Order,
	records []OutboxRecord,
) error {
	if db.failFirstSave.CompareAndSwap(true, false) {
		return ErrTransientWrite
	}
	db.mu.Lock()
	defer db.mu.Unlock()

	rec, exists := db.orders[orderID]
	if expectedVersion == 0 && exists {
		return cqrspersistence.ErrConcurrencyConflict
	}
	if expectedVersion > 0 && (!exists || rec.version != expectedVersion) {
		return cqrspersistence.ErrConcurrencyConflict
	}

	db.orders[orderID] = storedOrder{
		order:   order,
		version: expectedVersion + 1,
	}
	for i := range records {
		cp := records[i]
		cp.Payload = slices.Clone(cp.Payload)
		cp.Published = false
		db.outbox = append(db.outbox, cp)
	}
	return nil
}

// PendingOutbox returns unpublished outbox rows in insertion order.
func (db *MemoryDB) PendingOutbox(limit int) []OutboxRecord {
	db.mu.RLock()
	defer db.mu.RUnlock()

	var pending []OutboxRecord
	for i := range db.outbox {
		if db.outbox[i].Published {
			continue
		}
		cp := db.outbox[i]
		cp.Payload = slices.Clone(cp.Payload)
		pending = append(pending, cp)
		if limit > 0 && len(pending) >= limit {
			break
		}
	}
	return pending
}

// MarkOutboxPublished marks dispatched outbox rows as published after Watermill acks the publish.
func (db *MemoryDB) MarkOutboxPublished(ids ...string) {
	if len(ids) == 0 {
		return
	}
	done := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		done[id] = struct{}{}
	}
	db.mu.Lock()
	defer db.mu.Unlock()
	for i := range db.outbox {
		if _, ok := done[db.outbox[i].ID]; ok {
			db.outbox[i].Published = true
		}
	}
}

// OutboxObservability extracts cqrs.Observability identifiers recorded on rec.
func OutboxObservability(rec *OutboxRecord) cqrs.Observability {
	if rec == nil {
		return cqrs.Observability{}
	}
	return cqrs.Observability{
		TraceID:     rec.TraceID,
		CausationID: rec.CausationID,
	}
}

// SelectOrderSummary projects a joined read view directly into the Protobuf response contract.
func (db *MemoryDB) SelectOrderSummary(orderID string) (*pbqueries.OrderSummary, error) {
	db.mu.RLock()
	defer db.mu.RUnlock()
	rec, ok := db.orders[orderID]
	if !ok {
		return nil, cqrspersistence.ErrNotFound
	}
	return &pbqueries.OrderSummary{
		OrderId:      rec.order.ID,
		CustomerName: db.customers[rec.order.CustomerID],
		Status:       rec.order.Status,
		DisplayTotal: fmt.Sprintf("$%.2f", float64(rec.order.TotalCents)/100),
	}, nil
}
