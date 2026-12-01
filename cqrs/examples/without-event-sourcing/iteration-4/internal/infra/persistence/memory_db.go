package persistence

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"

	"eventsalsa.dev/cqrs"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/domain"
	pbqueries "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/queries"
	cqrspersistence "eventsalsa.dev/cqrs/persistence"
)

// ErrTransientWrite simulates a retryable storage fault.
var ErrTransientWrite = errors.New("transient database write conflict")

// ErrPersistentOutage simulates an unrecovered storage outage that exhausts retries.
var ErrPersistentOutage = errors.New("persistent storage outage")

type storedOrder struct {
	obs     cqrs.Observability
	order   domain.Order
	version int64
}

// MemoryDB simulates state-based SQL persistence implementing cqrspersistence.StateRepository[domain.Order]
// with optimistic concurrency control alongside direct presentation read queries (no event store).
type MemoryDB struct {
	orders        map[string]storedOrder
	customers     map[string]string
	mu            sync.RWMutex
	failFirstSave atomic.Bool
	persistentErr atomic.Bool
}

// NewMemoryDB constructs a pre-seeded in-memory database.
func NewMemoryDB() *MemoryDB {
	db := &MemoryDB{
		orders:    make(map[string]storedOrder),
		customers: map[string]string{"cust-42": "Ada Lovelace"},
	}
	db.failFirstSave.Store(true)
	return db
}

// SetPersistentFailure toggles simulated continuous storage failures so outer Watermill
// retry exhaustion and poison-queue routing can be exercised deterministically.
func (db *MemoryDB) SetPersistentFailure(enabled bool) {
	db.persistentErr.Store(enabled)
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

// Save stores folded Order state guarded by expectedVersion OCC, failing once initially to exercise retries.
func (db *MemoryDB) Save(ctx context.Context, orderID string, expectedVersion int64, order domain.Order) error {
	if db.persistentErr.Load() {
		return ErrPersistentOutage
	}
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

	obs, _ := cqrs.ObservabilityFromContext(ctx)
	db.orders[orderID] = storedOrder{
		obs:     obs,
		order:   order,
		version: expectedVersion + 1,
	}
	return nil
}

// LastObservability returns the cqrs.Observability recorded on the latest Save for orderID.
func (db *MemoryDB) LastObservability(orderID string) (cqrs.Observability, bool) {
	db.mu.RLock()
	defer db.mu.RUnlock()
	rec, ok := db.orders[orderID]
	if !ok {
		return cqrs.Observability{}, false
	}
	return rec.obs, true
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
