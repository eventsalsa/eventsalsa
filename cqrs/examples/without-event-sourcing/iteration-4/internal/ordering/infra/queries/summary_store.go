package queries

import (
	"fmt"
	"sync"

	"google.golang.org/protobuf/proto"

	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/domain"
	orderingqueries "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/ordering/queries"
)

// SummaryStore maintains Ordering's denormalized read model updated asynchronously via domain events.
type SummaryStore struct {
	summaries map[string]*orderingqueries.OrderSummary
	customers map[string]string
	mu        sync.RWMutex
}

// NewSummaryStore creates an async query read store seeded with customer display names.
func NewSummaryStore() *SummaryStore {
	return &SummaryStore{
		summaries: make(map[string]*orderingqueries.OrderSummary),
		customers: map[string]string{
			"cust-42":       "Ada Lovelace",
			"cust-declined": "Grace Hopper",
		},
	}
}

// ProjectPlaced initializes or updates the order summary view when an order is placed.
func (s *SummaryStore) ProjectPlaced(ev domain.OrderPlaced) {
	s.mu.Lock()
	defer s.mu.Unlock()
	name := s.customers[ev.CustomerID]
	if name == "" {
		name = ev.CustomerID
	}
	s.summaries[ev.OrderID] = &orderingqueries.OrderSummary{
		OrderId:      ev.OrderID,
		CustomerName: name,
		Status:       domain.StatusPlaced,
		DisplayTotal: fmt.Sprintf("$%.2f", float64(ev.TotalCents)/100.0),
	}
}

// ProjectConfirmed marks the projected summary view as CONFIRMED.
func (s *SummaryStore) ProjectConfirmed(ev domain.OrderConfirmed) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, ok := s.summaries[ev.OrderID]
	if !ok {
		cur = &orderingqueries.OrderSummary{OrderId: ev.OrderID}
	}
	cur.Status = domain.StatusConfirmed
	cur.CancelReason = ""
	s.summaries[ev.OrderID] = cur
}

// ProjectCanceled marks the projected summary view as CANCELED with reason.
func (s *SummaryStore) ProjectCanceled(ev domain.OrderCanceled) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, ok := s.summaries[ev.OrderID]
	if !ok {
		cur = &orderingqueries.OrderSummary{OrderId: ev.OrderID}
	}
	cur.Status = domain.StatusCanceled
	cur.CancelReason = ev.Reason
	s.summaries[ev.OrderID] = cur
}

// Select returns a cloned Protobuf OrderSummary view for orderID.
func (s *SummaryStore) Select(orderID string) (*orderingqueries.OrderSummary, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	cur, ok := s.summaries[orderID]
	if !ok {
		return nil, ErrSummaryNotFound
	}
	cloned, ok := proto.Clone(cur).(*orderingqueries.OrderSummary)
	if !ok {
		return nil, ErrSummaryNotFound
	}
	return cloned, nil
}
