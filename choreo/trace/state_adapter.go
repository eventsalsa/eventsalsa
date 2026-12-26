package trace

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"strings"
	"sync"
	"uuid"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/cqrs/persistence"
)

type stateEventCarrierKey struct{}

type stateEventEntry struct {
	eventName string
	state     choreo.TraceState
}

type stateEventCarrier struct {
	traceID string
	parent  choreo.TraceState
	cursors map[string]int
	entries []stateEventEntry
	pending []bufferedStep
	mu      sync.Mutex
}

func (c *stateEventCarrier) reset() {
	c.mu.Lock()
	c.entries = nil
	c.cursors = nil
	c.pending = nil
	c.mu.Unlock()
}

func (c *stateEventCarrier) replace(entries []stateEventEntry, pending []bufferedStep) {
	c.mu.Lock()
	c.entries = entries
	c.cursors = nil
	c.pending = pending
	c.mu.Unlock()
}

func (c *stateEventCarrier) takePending() []bufferedStep {
	c.mu.Lock()
	pending := c.pending
	c.entries = nil
	c.cursors = nil
	c.pending = nil
	c.mu.Unlock()
	return pending
}

func (c *stateEventCarrier) lookup(eventName string) (choreo.TraceState, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	var matchCount int
	var first choreo.TraceState
	for i := range c.entries {
		if c.entries[i].eventName == eventName {
			if matchCount == 0 {
				first = c.entries[i].state
			}
			matchCount++
		}
	}
	if matchCount == 0 {
		return choreo.TraceState{}, false
	}
	if matchCount == 1 {
		return first, true
	}

	if c.cursors == nil {
		c.cursors = make(map[string]int)
	}
	target := c.cursors[eventName]
	if target >= matchCount {
		return choreo.TraceState{}, false
	}
	var seen int
	for i := range c.entries {
		if c.entries[i].eventName != eventName {
			continue
		}
		if seen == target {
			c.cursors[eventName] = target + 1
			return c.entries[i].state, true
		}
		seen++
	}
	return choreo.TraceState{}, false
}

// StateEventContext returns a context carrying the pre-minted choreo.TraceState for the named
// event buffered by WrapStateAdapter on the current adapter execution attempt, along with true
// when found.
//
// When a single attempt emits one event with eventName, repeated lookups return that event's
// TraceState idempotently. When multiple events share eventName in one attempt, successive lookups
// advance through them in emission order and return (ctx, false) once exhausted. When ctx carries
// no WrapStateAdapter carrier or no matching event exists, ctx is returned unchanged with false.
func StateEventContext(ctx context.Context, eventName string) (context.Context, bool) {
	if ctx == nil {
		return nil, false
	}
	name := strings.TrimSpace(eventName)
	if name == "" {
		return ctx, false
	}
	carrier, ok := ctx.Value(stateEventCarrierKey{}).(*stateEventCarrier)
	if !ok || carrier == nil {
		return ctx, false
	}
	st, ok := carrier.lookup(name)
	if !ok {
		return ctx, false
	}
	return choreo.WithTraceState(ctx, st), true
}

type stateAdapterConfig[E any] struct {
	namer       func(event E) string
	metadata    func(id string, event E) map[string]any
	projections func(id, eventName string, event E) []ProjectionStep
}

// StateAdapterOption configures WrapStateAdapter.
type StateAdapterOption[E any] func(*stateAdapterConfig[E]) error

// WithStateEventNamer overrides the default struct-name extractor for emitted domain events.
// Passing nil returns an error even when rec is nil.
func WithStateEventNamer[E any](fn func(event E) string) StateAdapterOption[E] {
	return func(cfg *stateAdapterConfig[E]) error {
		if fn == nil {
			return errors.New("choreo/trace: state event namer cannot be nil")
		}
		cfg.namer = fn
		return nil
	}
}

// WithStateEventMetadata attaches optional step metadata to each emitted domain event.
// Passing nil returns an error even when rec is nil.
func WithStateEventMetadata[E any](fn func(id string, event E) map[string]any) StateAdapterOption[E] {
	return func(cfg *stateAdapterConfig[E]) error {
		if fn == nil {
			return errors.New("choreo/trace: state event metadata callback cannot be nil")
		}
		cfg.metadata = fn
		return nil
	}
}

// WithStateInlineProjections registers a callback producing inline KindProjection steps linked
// beneath each emitted domain event when adapter execution commits cleanly. Empty Delivery values
// default to choreo.DeliveryInline. Passing nil returns an error even when rec is nil.
func WithStateInlineProjections[E any](fn func(id, eventName string, event E) []ProjectionStep) StateAdapterOption[E] {
	return func(cfg *stateAdapterConfig[E]) error {
		if fn == nil {
			return errors.New("choreo/trace: state inline projections callback cannot be nil")
		}
		cfg.projections = fn
		return nil
	}
}

// WrapStateAdapter decorates a cqrs/persistence.Adapter for state-based persistence via
// persistence.ObserveAdapter so emitted domain events and optional inline projection updates are
// buffered per attempt and flushed to rec strictly when adapter execution returns nil.
//
// On every attempt dispatched through NewCommandHandler, WrapStateAdapter attaches a per-attempt
// carrier to ctx before invoking the underlying adapter. When decide returns non-empty events with
// nil error, event StepIDs and any inline projection steps are pre-minted into the carrier without
// writing to rec so outbox decorators can read them via StateEventContext. On error, rollback,
// zero-event decision, panic, or abnormal termination, all buffered entries are discarded so
// retries leave zero ghost spans.
//
// Inputs and options (non-empty bc, valid inner adapter, non-nil options and callbacks) are
// validated even when rec is nil.
func WrapStateAdapter[S, E any](
	rec *choreo.Recorder,
	bc string,
	inner persistence.Adapter[S, E],
	opts ...StateAdapterOption[E],
) (persistence.Adapter[S, E], error) {
	trimmedBC := strings.TrimSpace(bc)
	if trimmedBC == "" {
		return persistence.Adapter[S, E]{}, errors.New("choreo/trace: bounded context cannot be empty")
	}

	cfg := stateAdapterConfig[E]{
		namer: defaultStateEventName[E],
	}
	for i, opt := range opts {
		if opt == nil {
			return persistence.Adapter[S, E]{}, fmt.Errorf("choreo/trace: state adapter option at index %d cannot be nil", i)
		}
		if err := opt(&cfg); err != nil {
			return persistence.Adapter[S, E]{}, err
		}
	}
	if rec == nil {
		if _, err := persistence.ObserveAdapter(inner, persistence.AdapterObserver[S, E]{
			AfterExec: func(context.Context, string, error) {},
		}); err != nil {
			return persistence.Adapter[S, E]{}, err
		}
		return inner, nil
	}

	return persistence.ObserveAdapter(inner, newStateAdapterObserver[S](rec, trimmedBC, &cfg))
}

func newStateAdapterObserver[S, E any](
	rec *choreo.Recorder,
	bc string,
	cfg *stateAdapterConfig[E],
) persistence.AdapterObserver[S, E] {
	return persistence.AdapterObserver[S, E]{
		BeforeExec: func(ctx context.Context, _ string) context.Context {
			parent, hasParent := choreo.TraceStateFromContext(ctx)
			traceID := parent.TraceID
			if !hasParent || traceID == "" {
				traceID = uuid.New().String()
			}
			carrier := &stateEventCarrier{
				traceID: traceID,
				parent:  parent,
			}
			return context.WithValue(ctx, stateEventCarrierKey{}, carrier)
		},
		AfterDecide: func(ctx context.Context, id string, events []E) error {
			carrier, ok := ctx.Value(stateEventCarrierKey{}).(*stateEventCarrier)
			if !ok || carrier == nil {
				return errors.New("choreo/trace: missing state event carrier in context")
			}
			carrier.reset()
			if len(events) == 0 {
				return nil
			}
			entries, pending, buildErr := buildStateAttemptSteps(id, carrier.traceID, carrier.parent, events, cfg)
			if buildErr != nil {
				return buildErr
			}
			carrier.replace(entries, pending)
			return nil
		},
		AfterExec: func(ctx context.Context, _ string, execErr error) {
			carrier, ok := ctx.Value(stateEventCarrierKey{}).(*stateEventCarrier)
			if !ok || carrier == nil {
				return
			}
			pending := carrier.takePending()
			if execErr != nil {
				return
			}
			flushBufferedSteps(rec, bc, pending)
		},
	}
}

func buildStateAttemptSteps[E any](
	id string,
	traceID string,
	parent choreo.TraceState,
	events []E,
	cfg *stateAdapterConfig[E],
) ([]stateEventEntry, []bufferedStep, error) {
	entries := make([]stateEventEntry, 0, len(events))
	pending := make([]bufferedStep, 0, len(events))

	for _, ev := range events {
		name := strings.TrimSpace(cfg.namer(ev))
		if name == "" {
			return nil, nil, fmt.Errorf("choreo/trace: state adapter event namer returned empty name for %T", ev)
		}
		stepID := uuid.New().String()
		var meta map[string]any
		if cfg.metadata != nil {
			if m := cfg.metadata(id, ev); len(m) > 0 {
				meta = maps.Clone(m)
			}
		}
		evStep := &choreo.Step{
			StepID:   stepID,
			ParentID: parent.CurrentStepID,
			FlowKey:  parent.FlowKey,
			Kind:     choreo.KindEvent,
			Name:     name,
			Metadata: meta,
		}
		evState := choreo.TraceState{
			TraceID:       traceID,
			CurrentStepID: stepID,
			FlowKey:       parent.FlowKey,
		}
		entries = append(entries, stateEventEntry{
			eventName: name,
			state:     evState,
		})
		pending = append(pending, bufferedStep{
			traceID:   traceID,
			step:      evStep,
			bindEvent: true,
		})

		if cfg.projections == nil {
			continue
		}
		for _, proj := range cfg.projections(id, name, ev) {
			if strings.TrimSpace(proj.Name) == "" {
				return nil, nil, errors.New("choreo/trace: state inline projection name cannot be empty")
			}
			if strings.TrimSpace(proj.ReadModel) == "" {
				return nil, nil, errors.New("choreo/trace: state inline projection readModel cannot be empty")
			}
			if strings.TrimSpace(proj.Delivery) == "" {
				proj.Delivery = choreo.DeliveryInline
			}
			built := buildProjectionStep(proj)
			built.ParentID = stepID
			built.FlowKey = parent.FlowKey
			pending = append(pending, bufferedStep{
				traceID: traceID,
				step:    built,
			})
		}
	}

	return entries, pending, nil
}

func flushBufferedSteps(rec *choreo.Recorder, bc string, pending []bufferedStep) {
	if len(pending) == 0 {
		return
	}
	bcHandle := rec.BoundedContext(bc)
	for _, entry := range pending {
		stepCopy := *entry.step
		if len(entry.step.Metadata) > 0 {
			stepCopy.Metadata = maps.Clone(entry.step.Metadata)
		}
		stepCtx := choreo.WithTraceState(context.Background(), choreo.TraceState{
			TraceID:       entry.traceID,
			CurrentStepID: stepCopy.ParentID,
			FlowKey:       stepCopy.FlowKey,
		})
		bcHandle.RecordStep(stepCtx, &stepCopy)
		if entry.bindEvent {
			rec.BindTraceState(evtKey(stepCopy.StepID), choreo.TraceState{
				TraceID:       entry.traceID,
				CurrentStepID: stepCopy.StepID,
				FlowKey:       stepCopy.FlowKey,
			})
		}
	}
}

func defaultStateEventName[E any](ev E) string {
	v := any(ev)
	if v == nil {
		return ""
	}
	t := reflect.TypeOf(v)
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if name := strings.TrimSpace(t.Name()); name != "" {
		return name
	}
	return t.String()
}
