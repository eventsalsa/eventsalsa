package messaging

import (
	"slices"
	"sync"

	"github.com/ThreeDotsLabs/watermill/message"
)

// AuditEntry captures one asynchronously delivered in-BC domain event for side-effect logging.
type AuditEntry struct {
	EventID     string
	EventName   string
	OrderID     string
	TraceID     string
	CausationID string
}

// DomainAuditStore records in-BC domain events consumed asynchronously off TopicDomainEvents.
type DomainAuditStore struct {
	entries []AuditEntry
	mu      sync.RWMutex
}

// NewDomainAuditStore initializes an empty thread-safe in-BC audit log.
func NewDomainAuditStore() *DomainAuditStore {
	return &DomainAuditStore{}
}

// Entries returns a copy of recorded in-BC domain events.
func (s *DomainAuditStore) Entries() []AuditEntry {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return slices.Clone(s.entries)
}

// Handle implements a Watermill consumer handler recording internal domain events asynchronously.
func (s *DomainAuditStore) Handle(msg *message.Message) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.entries = append(s.entries, AuditEntry{
		EventID:     msg.Metadata.Get(HeaderEventID),
		EventName:   msg.Metadata.Get(HeaderEventName),
		OrderID:     msg.Metadata.Get(HeaderOrderID),
		TraceID:     msg.Metadata.Get(HeaderTraceID),
		CausationID: msg.Metadata.Get(HeaderCausationID),
	})
	return nil
}
