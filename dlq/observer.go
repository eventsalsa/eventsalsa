package dlq

import (
	"context"
	"fmt"
	"reflect"
	"time"
	"uuid"
)

// EntryStats contains passive telemetry for a newly enqueued entry.
// Raw payload bytes are intentionally excluded.
type EntryStats struct { //nolint:govet // fieldalignment: readability over marginal memory savings
	ID          uuid.UUID
	Queue       string
	Source      string
	OriginalID  string
	ParentID    *uuid.UUID
	SubjectID   string
	ErrorClass  ErrorClass
	Attempts    int
	HasPayload  bool
	PayloadSize int
	CreatedAt   time.Time
}

// ArchiveStats contains passive telemetry for an entry moved to the archive.
// Raw payload bytes are intentionally excluded.
type ArchiveStats struct { //nolint:govet // fieldalignment: readability over marginal memory savings
	ID                uuid.UUID
	Queue             string
	Source            string
	OriginalID        string
	ParentID          *uuid.UUID
	SubjectID         string
	ErrorClass        ErrorClass
	Attempts          int
	RedriveAttempts   int
	Outcome           Outcome
	Actor             string
	PayloadScrubbed   bool
	ArchivedAt        time.Time
	OriginalCreatedAt time.Time
}

// RedriveFailureStats contains passive telemetry for a failed redrive attempt.
// Raw payload bytes are intentionally excluded.
type RedriveFailureStats struct { //nolint:govet // fieldalignment: readability over marginal memory savings
	ID              uuid.UUID
	Queue           string
	Source          string
	OriginalID      string
	ErrorClass      ErrorClass
	RedriveAttempts int
	Actor           string
	Error           error
	FailedAt        time.Time
}

// ScrubStats contains passive telemetry for a subject payload scrub operation.
type ScrubStats struct { //nolint:govet // fieldalignment: readability over marginal memory savings
	SubjectID       string
	EntriesScrubbed int64
	ArchiveScrubbed int64
	ScrubbedAt      time.Time
}

// PurgeStats contains passive telemetry for a bounded archive purge operation.
type PurgeStats struct {
	OlderThan time.Time
	PurgedAt  time.Time
	Purged    int64
}

// Observer receives passive lifecycle telemetry from a dead-letter queue.
// Callbacks never expose raw payload bytes and execute synchronously after the
// underlying database transaction commits; implementations must be thread-safe
// and return promptly. When a DLQ method executes inside a caller-supplied
// transaction, callbacks are suppressed because the caller owns commit/rollback.
type Observer interface {
	// OnEnqueued is called after a new entry is inserted. Duplicate entries
	// matched by (queue, idempotency_key) do not trigger OnEnqueued.
	//nolint:gocritic // hugeParam: pass by value for immutable snapshot
	OnEnqueued(ctx context.Context, stats EntryStats)

	// OnRedriven is called after an entry is successfully redriven and archived.
	//nolint:gocritic // hugeParam: pass by value for immutable snapshot
	OnRedriven(ctx context.Context, stats ArchiveStats)

	// OnRedriveFailed is called after a failed redrive attempt is recorded.
	//nolint:gocritic // hugeParam: pass by value for immutable snapshot
	OnRedriveFailed(ctx context.Context, stats RedriveFailureStats)

	// OnResolved is called after an entry is manually resolved and archived.
	//nolint:gocritic // hugeParam: pass by value for immutable snapshot
	OnResolved(ctx context.Context, stats ArchiveStats)

	// OnDiscarded is called after an entry is manually discarded and archived.
	//nolint:gocritic // hugeParam: pass by value for immutable snapshot
	OnDiscarded(ctx context.Context, stats ArchiveStats)

	// OnScrubbed is called after a subject payload scrub completes.
	OnScrubbed(ctx context.Context, stats ScrubStats)

	// OnPurged is called after a bounded archive purge completes.
	OnPurged(ctx context.Context, stats PurgeStats)
}

// NoopObserver is an embeddable Observer implementation whose methods do nothing.
// Custom observers can embed NoopObserver to implement only the callbacks they need.
type NoopObserver struct{}

// OnEnqueued is a no-op implementation.
//
//nolint:gocritic // hugeParam: pass by value for immutable snapshot
func (NoopObserver) OnEnqueued(context.Context, EntryStats) {}

// OnRedriven is a no-op implementation.
//
//nolint:gocritic // hugeParam: pass by value for immutable snapshot
func (NoopObserver) OnRedriven(context.Context, ArchiveStats) {}

// OnRedriveFailed is a no-op implementation.
//
//nolint:gocritic // hugeParam: pass by value for immutable snapshot
func (NoopObserver) OnRedriveFailed(context.Context, RedriveFailureStats) {}

// OnResolved is a no-op implementation.
//
//nolint:gocritic // hugeParam: pass by value for immutable snapshot
func (NoopObserver) OnResolved(context.Context, ArchiveStats) {}

// OnDiscarded is a no-op implementation.
//
//nolint:gocritic // hugeParam: pass by value for immutable snapshot
func (NoopObserver) OnDiscarded(context.Context, ArchiveStats) {}

// OnScrubbed is a no-op implementation.
func (NoopObserver) OnScrubbed(context.Context, ScrubStats) {}

// OnPurged is a no-op implementation.
func (NoopObserver) OnPurged(context.Context, PurgeStats) {}

// MultiObserver combines multiple Observer implementations so every callback is
// forwarded to all observers in order, flattening nested multi-observers.
// Returns ErrEmptyObservers when no observers are provided or a nested
// multi-observer is empty, and ErrNilObserver when any observer (including a
// typed-nil or nested element) is nil.
func MultiObserver(observers ...Observer) (Observer, error) {
	if len(observers) == 0 {
		return nil, ErrEmptyObservers
	}

	filtered, err := flattenObservers(make([]Observer, 0, len(observers)), observers)
	if err != nil {
		return nil, err
	}

	if len(filtered) == 1 {
		return filtered[0], nil
	}
	return multiObserver(filtered), nil
}

func flattenObservers(dst, observers []Observer) ([]Observer, error) {
	for i, o := range observers {
		if isNilValue(o) {
			return nil, fmt.Errorf("observer at index %d: %w", i, ErrNilObserver)
		}
		if m, ok := o.(multiObserver); ok {
			if len(m) == 0 {
				return nil, fmt.Errorf("observer at index %d: %w", i, ErrEmptyObservers)
			}
			var err error
			dst, err = flattenObservers(dst, m)
			if err != nil {
				return nil, fmt.Errorf("observer at index %d: %w", i, err)
			}
			continue
		}
		dst = append(dst, o)
	}
	return dst, nil
}

func cloneParentID(id *uuid.UUID) *uuid.UUID {
	if id == nil {
		return nil
	}
	cp := *id
	return &cp
}

type multiObserver []Observer

//nolint:gocritic // hugeParam: pass by value for immutable snapshot
func (mo multiObserver) OnEnqueued(ctx context.Context, stats EntryStats) {
	for _, o := range mo {
		s := stats
		s.ParentID = cloneParentID(stats.ParentID)
		o.OnEnqueued(ctx, s)
	}
}

//nolint:gocritic // hugeParam: pass by value for immutable snapshot
func (mo multiObserver) OnRedriven(ctx context.Context, stats ArchiveStats) {
	for _, o := range mo {
		s := stats
		s.ParentID = cloneParentID(stats.ParentID)
		o.OnRedriven(ctx, s)
	}
}

//nolint:gocritic // hugeParam: pass by value for immutable snapshot
func (mo multiObserver) OnRedriveFailed(ctx context.Context, stats RedriveFailureStats) {
	for _, o := range mo {
		o.OnRedriveFailed(ctx, stats)
	}
}

//nolint:gocritic // hugeParam: pass by value for immutable snapshot
func (mo multiObserver) OnResolved(ctx context.Context, stats ArchiveStats) {
	for _, o := range mo {
		s := stats
		s.ParentID = cloneParentID(stats.ParentID)
		o.OnResolved(ctx, s)
	}
}

//nolint:gocritic // hugeParam: pass by value for immutable snapshot
func (mo multiObserver) OnDiscarded(ctx context.Context, stats ArchiveStats) {
	for _, o := range mo {
		s := stats
		s.ParentID = cloneParentID(stats.ParentID)
		o.OnDiscarded(ctx, s)
	}
}

func (mo multiObserver) OnScrubbed(ctx context.Context, stats ScrubStats) {
	for _, o := range mo {
		o.OnScrubbed(ctx, stats)
	}
}

func (mo multiObserver) OnPurged(ctx context.Context, stats PurgeStats) {
	for _, o := range mo {
		o.OnPurged(ctx, stats)
	}
}

func isNilValue(v any) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return rv.IsNil()
	default:
		return false
	}
}
