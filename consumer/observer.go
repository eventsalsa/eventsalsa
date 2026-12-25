package consumer

import (
	"context"
	"errors"
	"fmt"
	"time"
	"uuid"
)

var (
	// ErrEmptyObservers indicates that MultiObserver was called without any observers
	// or received an empty nested multi-observer.
	ErrEmptyObservers = errors.New("multi observer requires at least one observer")

	// ErrNilObserver indicates that a nil observer (including a typed-nil) was passed
	// to MultiObserver.
	ErrNilObserver = errors.New("observer is nil")
)

// BatchStats contains execution telemetry for a single handler batch.
type BatchStats struct { //nolint:govet // fieldalignment: readability over marginal memory savings
	HandlerName        string
	StartTransactionID uint64        // Checkpoint transaction ID prior to batch execution
	StartPosition      int64         // Checkpoint position prior to batch execution
	LastTransactionID  uint64        // Checkpoint transaction ID after batch execution
	LastPosition       int64         // Checkpoint position after batch execution
	HeadTransactionID  uint64        // Settled log head transaction ID
	HeadPosition       int64         // Settled log head position
	Lag                int64         // Remaining events behind the head cursor (HeadPosition - LastPosition, or 1 when HeadTransactionID > LastTransactionID with HeadPosition <= LastPosition)
	EventsRead         int           // Total events read in the batch window
	EventsHandled      int           // Events applied by the handler after registration filtering
	Duration           time.Duration // Total batch duration (probe + handle + checkpoint commit)
	Detached           bool          // True if the handler ran outside the daemon transaction
	IsReactor          bool          // True if the handler was registered as a Reactor
	Error              error         // Non-nil if batch execution failed
}

// DaemonStats contains periodic daemon health and lease telemetry.
type DaemonStats struct {
	InstanceID uuid.UUID
	IsLeader   bool
}

// DegradedStats captures a batch failure handled without stopping the daemon,
// such as a Retryable error or a failure under FailurePolicyRetry.
type DegradedStats struct { //nolint:govet // fieldalignment: readability over marginal memory savings
	HandlerName         string
	ConsecutiveFailures int
	FirstFailureAt      time.Time
	IsReactor           bool
	LastError           error
}

// PoisonBatchStats is reported after a Permanent failure or exhausted retries
// have been recorded by a poison handler and the checkpoint has advanced past
// the failing events.
type PoisonBatchStats struct { //nolint:govet // fieldalignment: readability over marginal memory savings
	HandlerName         string
	TargetTransactionID uint64
	TargetPosition      int64
	EventCount          int
	IsReactor           bool
	Cause               error
}

// UnregisteredHandlerStats reports an assigned handler row that is not
// registered on the current daemon instance.
type UnregisteredHandlerStats struct {
	HandlerName string
	InstanceID  uuid.UUID
}

// Observer receives runtime telemetry and lifecycle callbacks from a consumer Daemon.
// All callbacks are executed synchronously on the emitting goroutine; implementations must be
// thread-safe and return promptly so they do not stall handler progress.
type Observer interface {
	// OnBatchProcessed is called after every batch processing attempt (success or error).
	//nolint:gocritic // hugeParam: pass by value for immutable snapshot
	OnBatchProcessed(ctx context.Context, stats BatchStats)

	// OnHeartbeat is called after each successful heartbeat refresh.
	OnHeartbeat(ctx context.Context, stats DaemonStats)

	// OnHandlerDegraded is called when a handler fails without the failure
	// being fatal, so operators can alert on sustained degradation.
	OnHandlerDegraded(ctx context.Context, stats DegradedStats)

	// OnPoisonBatchSkipped is called after a Permanent failure is recorded by a
	// poison handler and the checkpoint advances past the batch.
	OnPoisonBatchSkipped(ctx context.Context, stats PoisonBatchStats)

	// OnRebalance is called when handler partition assignments are updated.
	OnRebalance(ctx context.Context, assignments map[string]uuid.UUID)

	// OnUnregisteredHandlerAssigned is called when an assignment references a
	// handler that is not registered on this daemon instance.
	OnUnregisteredHandlerAssigned(ctx context.Context, stats UnregisteredHandlerStats)
}

// NoopObserver is an embeddable Observer implementation whose methods do nothing.
// Custom observers can embed NoopObserver to implement only the callbacks they care about.
type NoopObserver struct{}

// OnBatchProcessed is a no-op implementation.
//
//nolint:gocritic // hugeParam: pass by value for immutable snapshot
func (NoopObserver) OnBatchProcessed(context.Context, BatchStats) {}

// OnHeartbeat is a no-op implementation.
func (NoopObserver) OnHeartbeat(context.Context, DaemonStats) {}

// OnHandlerDegraded is a no-op implementation.
func (NoopObserver) OnHandlerDegraded(context.Context, DegradedStats) {}

// OnPoisonBatchSkipped is a no-op implementation.
func (NoopObserver) OnPoisonBatchSkipped(context.Context, PoisonBatchStats) {}

// OnRebalance is a no-op implementation.
func (NoopObserver) OnRebalance(context.Context, map[string]uuid.UUID) {}

// OnUnregisteredHandlerAssigned is a no-op implementation.
func (NoopObserver) OnUnregisteredHandlerAssigned(context.Context, UnregisteredHandlerStats) {}

// MultiObserver combines multiple Observer implementations so every callback is forwarded
// to all observers in order, flattening nested multi-observers.
// Returns ErrEmptyObservers when no observers are provided or a nested multi-observer is
// empty, and ErrNilObserver when any observer (including a typed-nil or nested element)
// is nil.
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

type multiObserver []Observer

//nolint:gocritic // hugeParam: pass by value for immutable snapshot
func (mo multiObserver) OnBatchProcessed(ctx context.Context, stats BatchStats) {
	for _, o := range mo {
		o.OnBatchProcessed(ctx, stats)
	}
}

func (mo multiObserver) OnHeartbeat(ctx context.Context, stats DaemonStats) {
	for _, o := range mo {
		o.OnHeartbeat(ctx, stats)
	}
}

func (mo multiObserver) OnHandlerDegraded(ctx context.Context, stats DegradedStats) {
	for _, o := range mo {
		o.OnHandlerDegraded(ctx, stats)
	}
}

func (mo multiObserver) OnPoisonBatchSkipped(ctx context.Context, stats PoisonBatchStats) {
	for _, o := range mo {
		o.OnPoisonBatchSkipped(ctx, stats)
	}
}

func (mo multiObserver) OnRebalance(ctx context.Context, assignments map[string]uuid.UUID) {
	for _, o := range mo {
		o.OnRebalance(ctx, assignments)
	}
}

func (mo multiObserver) OnUnregisteredHandlerAssigned(ctx context.Context, stats UnregisteredHandlerStats) {
	for _, o := range mo {
		o.OnUnregisteredHandlerAssigned(ctx, stats)
	}
}
