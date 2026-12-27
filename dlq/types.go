package dlq

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"uuid"
)

const (
	// DefaultListLimit is applied when ListFilter.Limit or ArchiveFilter.Limit is 0.
	DefaultListLimit = 50

	// MaxListLimit is the maximum allowed Limit for ListFilter and ArchiveFilter.
	MaxListLimit = 500
)

// Status represents the lifecycle state of an active dead-letter entry.
type Status string

const (
	// StatusPending indicates an entry waiting to be redriven, resolved, or discarded.
	StatusPending Status = "pending"

	// StatusRedriving indicates an entry currently claimed under a redrive lease.
	StatusRedriving Status = "redriving"
)

// Valid reports whether s is a recognized active entry status.
func (s Status) Valid() bool {
	switch s {
	case StatusPending, StatusRedriving:
		return true
	default:
		return false
	}
}

// Outcome represents the terminal disposition of an archived dead-letter entry.
type Outcome string

const (
	// OutcomeRedriven indicates that the entry was successfully redriven.
	OutcomeRedriven Outcome = "redriven"

	// OutcomeResolved indicates that an operator manually resolved the entry.
	OutcomeResolved Outcome = "resolved"

	// OutcomeDiscarded indicates that an operator permanently discarded the entry.
	OutcomeDiscarded Outcome = "discarded"
)

// Valid reports whether o is a recognized archive outcome.
func (o Outcome) Valid() bool {
	switch o {
	case OutcomeRedriven, OutcomeResolved, OutcomeDiscarded:
		return true
	default:
		return false
	}
}

// ErrorClass categorizes the failure class of a dead-letter entry.
// Standard constants cover common adapter outcomes; callers may define
// additional domain-specific ErrorClass values freely.
type ErrorClass string

const (
	// ErrorClassRetriesExhausted indicates a transient failure that exhausted its retry budget.
	ErrorClassRetriesExhausted ErrorClass = "retries_exhausted"

	// ErrorClassPermanent indicates a non-retryable failure such as a domain or contract violation.
	ErrorClassPermanent ErrorClass = "permanent"

	// ErrorClassDecode indicates a payload or envelope decoding/unmarshaling failure.
	ErrorClassDecode ErrorClass = "decode_error"

	// ErrorClassPanic indicates a recovered panic during message or event handling.
	ErrorClassPanic ErrorClass = "panic"
)

// NewEntry describes a dead-letter entry to record in the active queue.
//
// Queue must be non-empty and non-blank, Attempts must be non-negative,
// ParentID (when non-nil) must not be uuid.Nil(), and Metadata (when non-empty)
// must be valid JSON. Empty Metadata defaults to "{}". Payload may be nil for
// metadata-only entries. CreatedAt defaults to the DLQ clock when zero.
type NewEntry struct { //nolint:govet // fieldalignment: readability over marginal memory savings
	Queue          string
	Source         string
	OriginalID     string
	ParentID       *uuid.UUID
	IdempotencyKey string
	SubjectID      string
	ErrorClass     ErrorClass
	ErrorMessage   string
	Attempts       int
	Payload        []byte
	Metadata       json.RawMessage
	CreatedAt      time.Time
}

// Validate checks NewEntry invariants without mutating the receiver.
func (e NewEntry) Validate() error { //nolint:gocritic // hugeParam: pass by value for immutable snapshot
	if strings.TrimSpace(e.Queue) == "" {
		return fmt.Errorf("%w: queue cannot be empty", ErrInvalidEntry)
	}
	if e.Attempts < 0 {
		return fmt.Errorf("%w: attempts must be >= 0 (got %d)", ErrInvalidEntry, e.Attempts)
	}
	if e.ParentID != nil && *e.ParentID == uuid.Nil() {
		return fmt.Errorf("%w: parent ID cannot be nil UUID", ErrInvalidEntry)
	}
	if len(e.Metadata) > 0 && !json.Valid(e.Metadata) {
		return fmt.Errorf("%w: metadata must be valid JSON", ErrInvalidEntry)
	}
	return nil
}

// Entry represents an active dead-letter queue record.
type Entry struct { //nolint:govet // fieldalignment: readability over marginal memory savings
	ID                uuid.UUID
	Queue             string
	Source            string
	OriginalID        string
	ParentID          *uuid.UUID
	IdempotencyKey    string
	SubjectID         string
	Status            Status
	ErrorClass        ErrorClass
	ErrorMessage      string
	Attempts          int
	RedriveAttempts   int
	LastRedriveError  string
	Payload           []byte
	PayloadScrubbedAt *time.Time
	Metadata          json.RawMessage
	LeasedUntil       *time.Time
	CreatedAt         time.Time
	UpdatedAt         time.Time
}

// ArchiveEntry represents a terminal dead-letter queue record moved to the archive.
type ArchiveEntry struct { //nolint:govet // fieldalignment: readability over marginal memory savings
	ID                uuid.UUID
	Queue             string
	Source            string
	OriginalID        string
	ParentID          *uuid.UUID
	IdempotencyKey    string
	SubjectID         string
	ErrorClass        ErrorClass
	ErrorMessage      string
	Attempts          int
	RedriveAttempts   int
	LastRedriveError  string
	Payload           []byte
	PayloadScrubbedAt *time.Time
	Metadata          json.RawMessage
	Outcome           Outcome
	Actor             string
	Note              string
	ArchivedAt        time.Time
	OriginalCreatedAt time.Time
}

// ListFilter narrows active entry queries.
//
// Zero Limit defaults to DefaultListLimit; valid values are 0..MaxListLimit.
// Offset must be >= 0.
type ListFilter struct { //nolint:govet // fieldalignment: readability over marginal memory savings
	Queue         string
	Status        Status
	ErrorClass    ErrorClass
	OriginalID    string
	SubjectID     string
	CreatedAfter  *time.Time
	CreatedBefore *time.Time
	Limit         int
	Offset        int
}

// Validate checks ListFilter invariants.
func (f ListFilter) Validate() error { //nolint:gocritic // hugeParam: pass by value for immutable snapshot
	if f.Status != "" && !f.Status.Valid() {
		return fmt.Errorf("%w: invalid status %q", ErrInvalidFilter, f.Status)
	}
	if f.Limit < 0 || f.Limit > MaxListLimit {
		return fmt.Errorf("%w: limit must be between 0 and %d (got %d)", ErrInvalidFilter, MaxListLimit, f.Limit)
	}
	if f.Offset < 0 {
		return fmt.Errorf("%w: offset must be >= 0 (got %d)", ErrInvalidFilter, f.Offset)
	}
	if f.CreatedAfter != nil && f.CreatedBefore != nil && f.CreatedAfter.After(*f.CreatedBefore) {
		return fmt.Errorf("%w: CreatedAfter cannot be after CreatedBefore", ErrInvalidFilter)
	}
	return nil
}

// ArchiveFilter narrows archived entry queries.
//
// Zero Limit defaults to DefaultListLimit; valid values are 0..MaxListLimit.
// Offset must be >= 0.
type ArchiveFilter struct { //nolint:govet // fieldalignment: readability over marginal memory savings
	Queue          string
	Outcome        Outcome
	ErrorClass     ErrorClass
	OriginalID     string
	SubjectID      string
	ArchivedAfter  *time.Time
	ArchivedBefore *time.Time
	Limit          int
	Offset         int
}

// Validate checks ArchiveFilter invariants.
func (f ArchiveFilter) Validate() error { //nolint:gocritic // hugeParam: pass by value for immutable snapshot
	if f.Outcome != "" && !f.Outcome.Valid() {
		return fmt.Errorf("%w: %w: %q", ErrInvalidFilter, ErrInvalidOutcome, f.Outcome)
	}
	if f.Limit < 0 || f.Limit > MaxListLimit {
		return fmt.Errorf("%w: limit must be between 0 and %d (got %d)", ErrInvalidFilter, MaxListLimit, f.Limit)
	}
	if f.Offset < 0 {
		return fmt.Errorf("%w: offset must be >= 0 (got %d)", ErrInvalidFilter, f.Offset)
	}
	if f.ArchivedAfter != nil && f.ArchivedBefore != nil && f.ArchivedAfter.After(*f.ArchivedBefore) {
		return fmt.Errorf("%w: ArchivedAfter cannot be after ArchivedBefore", ErrInvalidFilter)
	}
	return nil
}

// QueueStats summarizes active entries for a single queue.
type QueueStats struct {
	OldestPendingAt *time.Time
	Queue           string
	Pending         int64
	Redriving       int64
}

// Stats summarizes active entries across all queues.
type Stats struct {
	Queues         []QueueStats
	TotalPending   int64
	TotalRedriving int64
}

// ScrubResult reports the number of rows whose payloads were scrubbed.
type ScrubResult struct {
	EntriesScrubbed int64
	ArchiveScrubbed int64
}

// Redriver replays an active dead-letter entry outside a database transaction.
type Redriver interface {
	Redrive(ctx context.Context, entry Entry) error //nolint:gocritic // hugeParam: pass by value for immutable snapshot
}

// RedriverFunc adapts a function to the Redriver interface.
type RedriverFunc func(ctx context.Context, entry Entry) error

// Redrive calls f(ctx, entry), or returns ErrNilRedriver if f is nil.
func (f RedriverFunc) Redrive(ctx context.Context, entry Entry) error { //nolint:gocritic // hugeParam: pass by value for immutable snapshot
	if f == nil {
		return ErrNilRedriver
	}
	return f(ctx, entry)
}
