package consumer

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"eventsalsa.dev/store"
)

// ErrInvalidPartialApplyState indicates that a partialApplyFailure carried
// out-of-bounds indices or inconsistent handled event counts.
var ErrInvalidPartialApplyState = errors.New("invalid partial apply failure state")

// applier is the daemon's normalized view of a consumer handler. The six
// public handler shapes are adapted to this single interface so the batch
// loop, the executors, and concern decorators never branch on the handler shape.
type applier interface {
	// apply applies the events to the handler target. For transactional appliers the
	// provided tx also owns the checkpoint write. Detached appliers ignore tx and
	// receive nil.
	apply(ctx context.Context, tx pgx.Tx, events []store.PersistedEvent) (int, error)

	// transactional reports whether the daemon must hold a transaction open
	// across apply so the handler state and the checkpoint commit atomically.
	transactional() bool

	// supportsPartialCommit reports whether apply processes events one at a time
	// outside a daemon transaction and can therefore commit a succeeded prefix
	// before failing on a single event.
	supportsPartialCommit() bool
}

// partialApplyFailure records the batch-relative failure index and prefix count
// when a per-event detached handler fails partway through a batch.
type partialApplyFailure struct {
	cause          error
	lastHandledIdx int
	handledCount   int
}

func (e *partialApplyFailure) Error() string { return e.cause.Error() }

func (e *partialApplyFailure) Unwrap() error { return e.cause }

func applyDetachedPerEvent(
	ctx context.Context,
	events []store.PersistedEvent,
	handlerName string,
	invoke func(context.Context, store.PersistedEvent) error,
) (int, error) {
	for i := range events {
		if err := invoke(ctx, events[i]); err != nil {
			return i, &partialApplyFailure{
				cause:          fmt.Errorf("handle event %s for handler %s: %w", events[i].EventID, handlerName, err),
				lastHandledIdx: i,
				handledCount:   i,
			}
		}
	}

	return len(events), nil
}

func applyTxPerEvent(
	ctx context.Context,
	tx pgx.Tx,
	events []store.PersistedEvent,
	handlerName string,
	invoke func(context.Context, pgx.Tx, store.PersistedEvent) error,
) (int, error) {
	for i := range events {
		if err := invoke(ctx, tx, events[i]); err != nil {
			return i, fmt.Errorf("handle event %s for handler %s: %w", events[i].EventID, handlerName, err)
		}
	}

	return len(events), nil
}

type txEventApplier struct {
	handler TxProjection
}

func newTxEventApplier(p TxProjection) applier {
	return txEventApplier{handler: p}
}

func (a txEventApplier) apply(ctx context.Context, tx pgx.Tx, events []store.PersistedEvent) (int, error) {
	return applyTxPerEvent(ctx, tx, events, a.handler.Name(), a.handler.Handle)
}

func (txEventApplier) transactional() bool { return true }

func (txEventApplier) supportsPartialCommit() bool { return false }

type txReactorApplier struct {
	handler TxReactor
}

func newTxReactorApplier(r TxReactor) applier {
	return txReactorApplier{handler: r}
}

func (a txReactorApplier) apply(ctx context.Context, tx pgx.Tx, events []store.PersistedEvent) (int, error) {
	return applyTxPerEvent(ctx, tx, events, a.handler.Name(), a.handler.React)
}

func (txReactorApplier) transactional() bool { return true }

func (txReactorApplier) supportsPartialCommit() bool { return false }

type detachedEventApplier struct {
	handler DetachedProjection
}

func newDetachedEventApplier(p DetachedProjection) applier {
	return detachedEventApplier{handler: p}
}

func (a detachedEventApplier) apply(ctx context.Context, _ pgx.Tx, events []store.PersistedEvent) (int, error) {
	return applyDetachedPerEvent(ctx, events, a.handler.Name(), a.handler.Handle)
}

func (detachedEventApplier) transactional() bool { return false }

func (detachedEventApplier) supportsPartialCommit() bool { return true }

type reactorApplier struct {
	handler Reactor
}

func newReactorApplier(r Reactor) applier {
	return reactorApplier{handler: r}
}

func (a reactorApplier) apply(ctx context.Context, _ pgx.Tx, events []store.PersistedEvent) (int, error) {
	return applyDetachedPerEvent(ctx, events, a.handler.Name(), a.handler.React)
}

func (reactorApplier) transactional() bool { return false }

func (reactorApplier) supportsPartialCommit() bool { return true }

type txBatchApplier struct {
	handler TxBatchProjection
}

func newTxBatchApplier(p TxBatchProjection) applier {
	return txBatchApplier{handler: p}
}

func (a txBatchApplier) apply(ctx context.Context, tx pgx.Tx, events []store.PersistedEvent) (int, error) {
	if err := a.handler.Handle(ctx, tx, events); err != nil {
		return 0, fmt.Errorf("handle batch for handler %s: %w", a.handler.Name(), err)
	}

	return len(events), nil
}

func (txBatchApplier) transactional() bool { return true }

func (txBatchApplier) supportsPartialCommit() bool { return false }

type detachedBatchApplier struct {
	handler DetachedBatchProjection
}

func newDetachedBatchApplier(p DetachedBatchProjection) applier {
	return detachedBatchApplier{handler: p}
}

func (a detachedBatchApplier) apply(ctx context.Context, _ pgx.Tx, events []store.PersistedEvent) (int, error) {
	if err := a.handler.Handle(ctx, events); err != nil {
		return 0, fmt.Errorf("handle batch for handler %s: %w", a.handler.Name(), err)
	}

	return len(events), nil
}

func (detachedBatchApplier) transactional() bool { return false }

func (detachedBatchApplier) supportsPartialCommit() bool { return false }

// filterSpec is the resolved form of the registration filter options.
type filterSpec struct {
	streamTypes map[string]struct{}
	eventTypes  map[string]struct{}
}

func (s filterSpec) empty() bool {
	return len(s.streamTypes) == 0 && len(s.eventTypes) == 0
}

//nolint:gocritic // hugeParam: matches the store.PersistedEvent value contract
func (s filterSpec) matches(event store.PersistedEvent) bool {
	if len(s.streamTypes) > 0 {
		if _, ok := s.streamTypes[event.StreamType]; !ok {
			return false
		}
	}

	if len(s.eventTypes) > 0 {
		if _, ok := s.eventTypes[event.EventType]; !ok {
			return false
		}
	}

	return true
}

// filteredApplier narrows the batch to events matching the registration filter.
// Filtered-out events are skipped without error, so the executor still advances
// the checkpoint across the read window.
type filteredApplier struct {
	inner applier
	spec  filterSpec
}

func wrapFilters(inner applier, spec filterSpec) applier {
	if spec.empty() {
		return inner
	}

	return filteredApplier{inner: inner, spec: spec}
}

func (f filteredApplier) apply(ctx context.Context, tx pgx.Tx, events []store.PersistedEvent) (int, error) {
	filtered := make([]store.PersistedEvent, 0, len(events))
	origIndices := make([]int, 0, len(events))
	for i := range events {
		if f.spec.matches(events[i]) {
			filtered = append(filtered, events[i])
			origIndices = append(origIndices, i)
		}
	}

	if len(filtered) == 0 {
		return 0, nil
	}

	handled, err := f.inner.apply(ctx, tx, filtered)
	if err != nil {
		var pf *partialApplyFailure
		if errors.As(err, &pf) {
			if pf.lastHandledIdx < 0 || pf.lastHandledIdx >= len(origIndices) || pf.handledCount < 0 || pf.handledCount > pf.lastHandledIdx {
				return handled, fmt.Errorf("%w: lastHandledIdx=%d handledCount=%d filteredLen=%d: %w",
					ErrInvalidPartialApplyState, pf.lastHandledIdx, pf.handledCount, len(origIndices), err)
			}
			pf.lastHandledIdx = origIndices[pf.lastHandledIdx]
		}
	}

	return handled, err
}

func (f filteredApplier) transactional() bool { return f.inner.transactional() }

func (f filteredApplier) supportsPartialCommit() bool { return f.inner.supportsPartialCommit() }
