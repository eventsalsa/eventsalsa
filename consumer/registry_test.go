package consumer

import (
	"context"
	"errors"
	"math"
	"testing"

	"github.com/jackc/pgx/v5"

	"eventsalsa.dev/consumer/failure"
	"eventsalsa.dev/store"
)

type stubTxProjection struct {
	name    string
	handled []store.PersistedEvent
	err     error
}

func (p *stubTxProjection) Name() string { return p.name }

//nolint:gocritic // hugeParam: implements the TxProjection contract
func (p *stubTxProjection) Handle(_ context.Context, _ pgx.Tx, event store.PersistedEvent) error {
	if p.err != nil {
		return p.err
	}
	p.handled = append(p.handled, event)
	return nil
}

type stubDetachedProjection struct {
	name    string
	handled []store.PersistedEvent
	err     error
	ctxErr  error
}

func (p *stubDetachedProjection) Name() string { return p.name }

//nolint:gocritic // hugeParam: implements the DetachedProjection contract
func (p *stubDetachedProjection) Handle(ctx context.Context, event store.PersistedEvent) error {
	p.ctxErr = ctx.Err()
	if p.err != nil {
		return p.err
	}
	p.handled = append(p.handled, event)
	return nil
}

type stubBatchProjection struct {
	name  string
	calls int
	err   error
}

func (p *stubBatchProjection) Name() string { return p.name }

func (p *stubBatchProjection) Handle(_ context.Context, _ pgx.Tx, _ []store.PersistedEvent) error {
	p.calls++
	return p.err
}

type stubDetachedBatchProjection struct {
	name  string
	calls int
	err   error
}

func (p *stubDetachedBatchProjection) Name() string { return p.name }

func (p *stubDetachedBatchProjection) Handle(_ context.Context, _ []store.PersistedEvent) error {
	p.calls++
	return p.err
}

type stubReactor struct {
	name    string
	handled []store.PersistedEvent
	err     error
	errByID map[int64]error
	ctxErr  error
}

func (r *stubReactor) Name() string { return r.name }

//nolint:gocritic // hugeParam: implements the Reactor contract
func (r *stubReactor) React(ctx context.Context, event store.PersistedEvent) error {
	r.ctxErr = ctx.Err()
	if err, ok := r.errByID[event.GlobalPosition]; ok {
		return err
	}
	if r.err != nil {
		return r.err
	}
	r.handled = append(r.handled, event)
	return nil
}

type stubTxReactor struct {
	name    string
	handled []store.PersistedEvent
	txs     []pgx.Tx
	err     error
	errByID map[int64]error
	ctxErr  error
}

func (r *stubTxReactor) Name() string { return r.name }

//nolint:gocritic // hugeParam: implements the TxReactor contract
func (r *stubTxReactor) React(ctx context.Context, tx pgx.Tx, event store.PersistedEvent) error {
	r.ctxErr = ctx.Err()
	r.txs = append(r.txs, tx)
	if err, ok := r.errByID[event.GlobalPosition]; ok {
		return err
	}
	if r.err != nil {
		return r.err
	}
	r.handled = append(r.handled, event)
	return nil
}

func unitTestEvent(position int64, streamType string) store.PersistedEvent {
	return store.PersistedEvent{
		GlobalPosition: position,
		StreamType:     streamType,
		StreamID:       streamType,
		StreamVersion:  position,
	}
}

func TestRegistryAddInfersHandlerShape(t *testing.T) {
	tests := []struct {
		name          string
		projection    any
		transactional bool
	}{
		{"transactional per-event", &stubTxProjection{name: "a"}, true},
		{"detached per-event", &stubDetachedProjection{name: "b"}, false},
		{"transactional batch", &stubBatchProjection{name: "c"}, true},
		{"detached batch", &stubDetachedBatchProjection{name: "d"}, false},
		{"reactor", &stubReactor{name: "e"}, false},
		{"tx reactor", &stubTxReactor{name: "f"}, true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			registry := NewRegistry()
			if err := registry.Add(tc.projection); err != nil {
				t.Fatalf("Add() error = %v", err)
			}
			if len(registry.registrations) != 1 {
				t.Fatalf("registrations = %d, want 1", len(registry.registrations))
			}
			if got := registry.registrations[0].applier.transactional(); got != tc.transactional {
				t.Fatalf("transactional() = %v, want %v", got, tc.transactional)
			}
		})
	}
}

func TestRegistryAddReactorAndBoundedRetryOptions(t *testing.T) {
	t.Run("reactor defaults", func(t *testing.T) {
		registry := NewRegistry()
		if err := registry.AddReactor(&stubReactor{name: "orders-reactor"}); err != nil {
			t.Fatalf("AddReactor() error = %v", err)
		}

		reg := registry.registrations[0]
		if !reg.isReactor {
			t.Fatal("isReactor = false, want true")
		}
		if !reg.partialCommit {
			t.Fatal("partialCommit = false, want true by default for Reactors")
		}
		if reg.policy != FailurePolicyRetry {
			t.Fatalf("policy = %v, want FailurePolicyRetry", reg.policy)
		}
		if reg.maxRetries != 0 {
			t.Fatalf("maxRetries = %d, want 0 (unlimited by default)", reg.maxRetries)
		}
		if reg.startPosition != startFromHead || reg.startCursor != nil {
			t.Fatalf("start = (%v, %v), want (startFromHead, nil)", reg.startPosition, reg.startCursor)
		}
	})

	t.Run("nil reactor rejected", func(t *testing.T) {
		var nilReactor *stubReactor
		if err := NewRegistry().AddReactor(nilReactor); !errors.Is(err, ErrNilHandler) {
			t.Fatalf("AddReactor(nil) error = %v, want %v", err, ErrNilHandler)
		}
	})

	t.Run("max retries validation and defaults", func(t *testing.T) {
		if err := NewRegistry().AddReactor(&stubReactor{name: "neg"}, WithMaxRetries(-1)); !errors.Is(err, ErrInvalidMaxRetries) {
			t.Fatalf("WithMaxRetries(-1) error = %v, want %v", err, ErrInvalidMaxRetries)
		}

		if err := NewRegistry().AddReactor(
			&stubReactor{name: "conflict"},
			WithMaxRetries(3),
			WithFailurePolicy(FailurePolicyFailFast),
		); !errors.Is(err, ErrConflictingFailurePolicy) {
			t.Fatalf("WithMaxRetries+FailFast error = %v, want %v", err, ErrConflictingFailurePolicy)
		}

		txReg := NewRegistry()
		if err := txReg.AddTxProjection(&stubTxProjection{name: "tx-bounded"}, WithMaxRetries(2)); err != nil {
			t.Fatalf("AddTxProjection(WithMaxRetries) error = %v", err)
		}
		if txReg.registrations[0].policy != FailurePolicyRetry {
			t.Fatalf("tx policy = %v, want FailurePolicyRetry when WithMaxRetries > 0", txReg.registrations[0].policy)
		}
		if txReg.registrations[0].partialCommit {
			t.Fatal("tx partialCommit = true, want false")
		}

		detReg := NewRegistry()
		if err := detReg.AddDetachedProjection(&stubDetachedProjection{name: "det-bounded"}, WithMaxRetries(2)); err != nil {
			t.Fatalf("AddDetachedProjection(WithMaxRetries) error = %v", err)
		}
		if !detReg.registrations[0].partialCommit {
			t.Fatal("detached per-event partialCommit = false, want true when WithMaxRetries > 0")
		}

		detBatchReg := NewRegistry()
		if err := detBatchReg.AddDetachedBatchProjection(&stubDetachedBatchProjection{name: "det-batch-bounded"}, WithMaxRetries(2)); err != nil {
			t.Fatalf("AddDetachedBatchProjection(WithMaxRetries) error = %v", err)
		}
		if detBatchReg.registrations[0].partialCommit {
			t.Fatal("detached batch partialCommit = true, want false")
		}
	})

	t.Run("partial batch commit option", func(t *testing.T) {
		detReg := NewRegistry()
		if err := detReg.AddDetachedProjection(&stubDetachedProjection{name: "optin"}, WithPartialBatchCommit()); err != nil {
			t.Fatalf("AddDetachedProjection(WithPartialBatchCommit) error = %v", err)
		}
		if !detReg.registrations[0].partialCommit {
			t.Fatal("partialCommit = false, want true")
		}

		for name, h := range map[string]any{
			"tx-event":       &stubTxProjection{name: "tx-e"},
			"tx-batch":       &stubBatchProjection{name: "tx-b"},
			"detached-batch": &stubDetachedBatchProjection{name: "det-b"},
			"tx-reactor":     &stubTxReactor{name: "tx-r"},
		} {
			if err := NewRegistry().Add(h, WithPartialBatchCommit()); !errors.Is(err, ErrUnsupportedPartialCommit) {
				t.Fatalf("%s Add(WithPartialBatchCommit) error = %v, want %v", name, err, ErrUnsupportedPartialCommit)
			}
		}
	})
}

func TestRegistryRejectsInvalidRegistrations(t *testing.T) {
	if err := NewRegistry().Add(nil); !errors.Is(err, ErrNilHandler) {
		t.Fatalf("Add(nil) error = %v, want %v", err, ErrNilHandler)
	}

	var typedNil *stubTxProjection
	registry := NewRegistry()
	if err := registry.Add(typedNil); !errors.Is(err, ErrNilHandler) {
		t.Fatalf("Add(typed nil) error = %v, want %v", err, ErrNilHandler)
	}

	if err := NewRegistry().AddTxProjection(&stubTxProjection{}); !errors.Is(err, ErrEmptyHandlerName) {
		t.Fatalf("AddTxProjection(empty name) error = %v, want %v", err, ErrEmptyHandlerName)
	}

	duplicates := NewRegistry()
	if err := duplicates.AddTxProjection(&stubTxProjection{name: "dup"}); err != nil {
		t.Fatalf("first Add() error = %v", err)
	}
	if err := duplicates.AddTxProjection(&stubTxProjection{name: "dup"}); !errors.Is(err, ErrDuplicateHandlerName) {
		t.Fatalf("duplicate Add() error = %v, want %v", err, ErrDuplicateHandlerName)
	}

	if err := NewRegistry().Add(struct{}{}); !errors.Is(err, ErrUnknownHandlerShape) {
		t.Fatalf("Add(struct{}{}) error = %v, want %v", err, ErrUnknownHandlerShape)
	}

	if err := NewRegistry().validate(); err != nil {
		t.Fatalf("validate(empty registry) error = %v, want nil", err)
	}
}

func TestRegistryFiltersLimitAppliedEvents(t *testing.T) {
	inner := &stubDetachedProjection{name: "filtered"}
	registry := NewRegistry()
	if err := registry.Add(inner, OnStreamTypes("order"), OnEventTypes("OrderPlaced")); err != nil {
		t.Fatalf("Add() error = %v", err)
	}

	events := []store.PersistedEvent{
		{GlobalPosition: 1, StreamType: "order", EventType: "OrderPlaced"},
		{GlobalPosition: 2, StreamType: "order", EventType: "OrderCancelled"},
		{GlobalPosition: 3, StreamType: "user", EventType: "OrderPlaced"},
	}

	handled, err := registry.registrations[0].applier.apply(context.Background(), nil, events)
	if err != nil {
		t.Fatalf("apply() error = %v", err)
	}
	if handled != 1 {
		t.Fatalf("handled = %d, want 1", handled)
	}
	if len(inner.handled) != 1 || inner.handled[0].GlobalPosition != 1 {
		t.Fatalf("inner handled = %v, want only position 1", inner.handled)
	}
}

func TestFilteredApplierForwardsTransactional(t *testing.T) {
	filtered := wrapFilters(newTxEventApplier(&stubTxProjection{name: "a"}), filterSpec{streamTypes: map[string]struct{}{"x": {}}})
	if !filtered.transactional() {
		t.Fatal("filtered transactional applier reports non-transactional")
	}

	detached := wrapFilters(newDetachedEventApplier(&stubDetachedProjection{name: "b"}), filterSpec{eventTypes: map[string]struct{}{"y": {}}})
	if detached.transactional() {
		t.Fatal("filtered detached applier reports transactional")
	}
}

func TestFromHandlersRegistersClassicShape(t *testing.T) {
	registry := FromHandlers(&stubTxProjection{name: "alpha"}, &stubTxProjection{name: "beta"})
	if err := registry.validate(); err != nil {
		t.Fatalf("validate() error = %v", err)
	}
	if len(registry.registrations) != 2 {
		t.Fatalf("registrations = %d, want 2", len(registry.registrations))
	}
	if !registry.registrations[0].applier.transactional() {
		t.Fatal("classic projection should be transactional")
	}
}

func TestFromHandlersInfersEveryHandlerShape(t *testing.T) {
	tests := []struct {
		name          string
		projection    any
		transactional bool
		policy        FailurePolicy
		start         startPosition
	}{
		{"tx-event", &stubTxProjection{name: "tx-event"}, true, FailurePolicyFailFast, startFromBeginning},
		{"detached-event", &stubDetachedProjection{name: "detached-event"}, false, FailurePolicyRetry, startFromBeginning},
		{"tx-batch", &stubBatchProjection{name: "tx-batch"}, true, FailurePolicyFailFast, startFromBeginning},
		{"detached-batch", &stubDetachedBatchProjection{name: "detached-batch"}, false, FailurePolicyRetry, startFromBeginning},
		{"reactor", &stubReactor{name: "reactor"}, false, FailurePolicyRetry, startFromHead},
		{"tx-reactor", &stubTxReactor{name: "tx-reactor"}, true, FailurePolicyFailFast, startFromHead},
	}

	projections := make([]any, 0, len(tests))
	for _, tc := range tests {
		projections = append(projections, tc.projection)
	}

	registry := FromHandlers(projections...)
	if err := registry.validate(); err != nil {
		t.Fatalf("validate() error = %v", err)
	}
	if len(registry.registrations) != len(tests) {
		t.Fatalf("registrations = %d, want %d", len(registry.registrations), len(tests))
	}

	for i, tc := range tests {
		got := registry.registrations[i]
		if got.name != tc.name {
			t.Fatalf("registration[%d].name = %q, want %q", i, got.name, tc.name)
		}
		if got := got.applier.transactional(); got != tc.transactional {
			t.Fatalf("%s transactional() = %v, want %v", tc.name, got, tc.transactional)
		}
		if got.policy != tc.policy {
			t.Fatalf("%s policy = %v, want %v", tc.name, got.policy, tc.policy)
		}
		if got.startPosition != tc.start || got.startCursor != nil {
			t.Fatalf("%s start = (%v, %v), want (%v, nil)", tc.name, got.startPosition, got.startCursor, tc.start)
		}
	}
}

func TestFromHandlersRecordsUnknownShapeForStart(t *testing.T) {
	registry := FromHandlers(&stubTxProjection{name: "valid"}, struct{}{})
	if err := registry.validate(); !errors.Is(err, ErrUnknownHandlerShape) {
		t.Fatalf("validate() error = %v, want %v", err, ErrUnknownHandlerShape)
	}
}

func TestBatchApplierCallsHandlerOnce(t *testing.T) {
	projection := &stubBatchProjection{name: "batch"}
	applier := newTxBatchApplier(projection)

	handled, err := applier.apply(context.Background(), nil, []store.PersistedEvent{unitTestEvent(1, "a"), unitTestEvent(2, "a")})
	if err != nil {
		t.Fatalf("apply() error = %v", err)
	}
	if projection.calls != 1 {
		t.Fatalf("handler calls = %d, want 1", projection.calls)
	}
	if handled != 2 {
		t.Fatalf("handled = %d, want 2", handled)
	}
}

func allHandlerShapeFactories() []struct {
	label string
	make  func(name string) any
} {
	return []struct {
		label string
		make  func(name string) any
	}{
		{"tx-event", func(name string) any { return &stubTxProjection{name: name} }},
		{"detached-event", func(name string) any { return &stubDetachedProjection{name: name} }},
		{"tx-batch", func(name string) any { return &stubBatchProjection{name: name} }},
		{"detached-batch", func(name string) any { return &stubDetachedBatchProjection{name: name} }},
		{"reactor", func(name string) any { return &stubReactor{name: name} }},
		{"tx-reactor", func(name string) any { return &stubTxReactor{name: name} }},
	}
}

func TestRegistryStartPositionOptions(t *testing.T) {
	t.Run("projections default to startFromBeginning and reactors default to startFromHead", func(t *testing.T) {
		wantDefault := map[string]startPosition{
			"tx-event":       startFromBeginning,
			"detached-event": startFromBeginning,
			"tx-batch":       startFromBeginning,
			"detached-batch": startFromBeginning,
			"reactor":        startFromHead,
			"tx-reactor":     startFromHead,
		}
		for _, factory := range allHandlerShapeFactories() {
			registry := NewRegistry()
			if err := registry.Add(factory.make(factory.label)); err != nil {
				t.Fatalf("%s Add() error = %v", factory.label, err)
			}
			reg := registry.registrations[0]
			if reg.startPosition != wantDefault[factory.label] || reg.startCursor != nil {
				t.Fatalf("%s Add() default start = (%v, %v), want (%v, nil)", factory.label, reg.startPosition, reg.startCursor, wantDefault[factory.label])
			}
		}

		typedReg := NewRegistry()
		if err := typedReg.AddTxProjection(&stubTxProjection{name: "tx"}); err != nil {
			t.Fatalf("AddTxProjection() error = %v", err)
		}
		if err := typedReg.AddDetachedProjection(&stubDetachedProjection{name: "det"}); err != nil {
			t.Fatalf("AddDetachedProjection() error = %v", err)
		}
		if err := typedReg.AddTxBatchProjection(&stubBatchProjection{name: "txb"}); err != nil {
			t.Fatalf("AddTxBatchProjection() error = %v", err)
		}
		if err := typedReg.AddDetachedBatchProjection(&stubDetachedBatchProjection{name: "detb"}); err != nil {
			t.Fatalf("AddDetachedBatchProjection() error = %v", err)
		}
		if err := typedReg.AddReactor(&stubReactor{name: "react"}); err != nil {
			t.Fatalf("AddReactor() error = %v", err)
		}
		if err := typedReg.AddTxReactor(&stubTxReactor{name: "tx-react"}); err != nil {
			t.Fatalf("AddTxReactor() error = %v", err)
		}
		for _, reg := range typedReg.registrations {
			want := startFromBeginning
			if reg.isReactor {
				want = startFromHead
			}
			if reg.startPosition != want || reg.startCursor != nil {
				t.Fatalf("typed %s default start = (%v, %v), want (%v, nil)", reg.name, reg.startPosition, reg.startCursor, want)
			}
		}

		fromAll := FromHandlers(
			&stubTxProjection{name: "tx"},
			&stubDetachedProjection{name: "det"},
			&stubBatchProjection{name: "txb"},
			&stubDetachedBatchProjection{name: "detb"},
			&stubReactor{name: "react"},
			&stubTxReactor{name: "tx-react"},
		)
		for _, reg := range fromAll.registrations {
			want := startFromBeginning
			if reg.isReactor {
				want = startFromHead
			}
			if reg.startPosition != want || reg.startCursor != nil {
				t.Fatalf("FromHandlers %s start = (%v, %v), want (%v, nil)", reg.name, reg.startPosition, reg.startCursor, want)
			}
		}

		// Explicit WithStartFromBeginning overrides Reactor's default startFromHead.
		explicitBegin := NewRegistry()
		if err := explicitBegin.AddReactor(&stubReactor{name: "react-begin"}, WithStartFromBeginning()); err != nil {
			t.Fatalf("AddReactor(WithStartFromBeginning) error = %v", err)
		}
		if got := explicitBegin.registrations[0]; got.startPosition != startFromBeginning || got.startCursor != nil {
			t.Fatalf("AddReactor(WithStartFromBeginning) = (%v, %v), want (startFromBeginning, nil)", got.startPosition, got.startCursor)
		}
	})

	t.Run("explicit start options work across all handler shapes", func(t *testing.T) {
		validCursor := store.Cursor{TransactionID: 42, GlobalPosition: 100}
		boundaryCursor := store.Cursor{TransactionID: 42, GlobalPosition: 0}
		maxCursor := store.Cursor{TransactionID: ^uint64(0), GlobalPosition: math.MaxInt64}

		for _, factory := range allHandlerShapeFactories() {
			t.Run(factory.label, func(t *testing.T) {
				rBegin := NewRegistry()
				if err := rBegin.Add(factory.make("begin"), WithStartFromBeginning()); err != nil {
					t.Fatalf("WithStartFromBeginning error = %v", err)
				}
				if got := rBegin.registrations[0]; got.startPosition != startFromBeginning || got.startCursor != nil {
					t.Fatalf("got = (%v, %v), want beginning", got.startPosition, got.startCursor)
				}

				rHead := NewRegistry()
				if err := rHead.Add(factory.make("head"), WithStartFromHead()); err != nil {
					t.Fatalf("WithStartFromHead error = %v", err)
				}
				if got := rHead.registrations[0]; got.startPosition != startFromHead || got.startCursor != nil {
					t.Fatalf("got = (%v, %v), want (startFromHead, nil)", got.startPosition, got.startCursor)
				}

				for name, cur := range map[string]store.Cursor{
					"positive": validCursor,
					"tx_zero":  boundaryCursor,
					"max_vals": maxCursor,
				} {
					rCur := NewRegistry()
					if err := rCur.Add(factory.make("cur-"+name), WithStartFromCursor(cur)); err != nil {
						t.Fatalf("WithStartFromCursor(%s) error = %v", name, err)
					}
					if got := rCur.registrations[0]; got.startPosition != startFromCursor || got.startCursor == nil || *got.startCursor != cur {
						t.Fatalf("got = (%v, %v), want (startFromCursor, %+v)", got.startPosition, got.startCursor, cur)
					}
				}
			})
		}
	})

	t.Run("combines cleanly with filters, retries, partial commit, and poison handler", func(t *testing.T) {
		poison := func(context.Context, string, []store.PersistedEvent, error) error { return nil }
		reg := NewRegistry()
		if err := reg.AddReactor(
			&stubReactor{name: "combo-reactor"},
			OnStreamTypes("Order"),
			OnEventTypes("OrderConfirmed"),
			WithMaxRetries(3),
			WithPoisonHandler(poison),
			WithStartFromHead(),
		); err != nil {
			t.Fatalf("AddReactor() error = %v", err)
		}
		got := reg.registrations[0]
		if got.startPosition != startFromHead || got.maxRetries != 3 || !got.partialCommit || got.poison == nil {
			t.Fatalf("unexpected combined registration: %+v", got)
		}

		detReg := NewRegistry()
		if err := detReg.AddDetachedProjection(
			&stubDetachedProjection{name: "combo-det"},
			WithPartialBatchCommit(),
			WithStartFromCursor(store.Cursor{TransactionID: 5, GlobalPosition: 10}),
		); err != nil {
			t.Fatalf("AddDetachedProjection() error = %v", err)
		}
		if !detReg.registrations[0].partialCommit || detReg.registrations[0].startPosition != startFromCursor {
			t.Fatalf("unexpected detached registration: %+v", detReg.registrations[0])
		}
	})

	t.Run("idempotent duplicate start options succeed", func(t *testing.T) {
		cur := store.Cursor{TransactionID: 9, GlobalPosition: 15}
		cases := []struct {
			name string
			opts []RegistrationOption
		}{
			{"beginning twice", []RegistrationOption{WithStartFromBeginning(), WithStartFromBeginning()}},
			{"head twice", []RegistrationOption{WithStartFromHead(), WithStartFromHead()}},
			{"identical cursor twice", []RegistrationOption{WithStartFromCursor(cur), WithStartFromCursor(cur)}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if err := NewRegistry().Add(&stubReactor{name: "idem"}, tc.opts...); err != nil {
					t.Fatalf("Add() error = %v", err)
				}
			})
		}
	})

	t.Run("invalid handlers with start options return handler errors", func(t *testing.T) {
		if err := NewRegistry().Add(nil, WithStartFromHead()); !errors.Is(err, ErrNilHandler) {
			t.Fatalf("Add(nil, WithStartFromHead()) = %v, want ErrNilHandler", err)
		}
		var typedNil *stubReactor
		if err := NewRegistry().Add(typedNil, WithStartFromHead()); !errors.Is(err, ErrNilHandler) {
			t.Fatalf("Add(typed nil) = %v, want ErrNilHandler", err)
		}
		if err := NewRegistry().AddReactor(&stubReactor{name: "   \t"}, WithStartFromHead()); !errors.Is(err, ErrEmptyHandlerName) {
			t.Fatalf("whitespace name = %v, want ErrEmptyHandlerName", err)
		}
		if err := NewRegistry().Add(struct{}{}, WithStartFromHead()); !errors.Is(err, ErrUnknownHandlerShape) {
			t.Fatalf("unknown shape = %v, want ErrUnknownHandlerShape", err)
		}

		dup := NewRegistry()
		if err := dup.AddReactor(&stubReactor{name: "dup"}, WithStartFromHead()); err != nil {
			t.Fatalf("first AddReactor error = %v", err)
		}
		if err := dup.AddTxProjection(&stubTxProjection{name: "dup"}, WithStartFromBeginning()); !errors.Is(err, ErrDuplicateHandlerName) {
			t.Fatalf("duplicate across start modes = %v, want ErrDuplicateHandlerName", err)
		}
		if err := dup.validate(); !errors.Is(err, ErrDuplicateHandlerName) {
			t.Fatalf("validate() = %v, want ErrDuplicateHandlerName", err)
		}
	})

	t.Run("invalid start cursors rejected", func(t *testing.T) {
		badCursors := []struct {
			name   string
			cursor store.Cursor
		}{
			{"zero cursor", store.Cursor{}},
			{"zero tx positive position", store.Cursor{TransactionID: 0, GlobalPosition: 5}},
			{"zero tx negative position", store.Cursor{TransactionID: 0, GlobalPosition: -1}},
			{"positive tx negative position", store.Cursor{TransactionID: 10, GlobalPosition: -1}},
			{"positive tx min int64 position", store.Cursor{TransactionID: 10, GlobalPosition: math.MinInt64}},
		}
		for _, tc := range badCursors {
			t.Run(tc.name, func(t *testing.T) {
				reg := NewRegistry()
				err := reg.Add(&stubReactor{name: "bad-cur"}, WithStartFromCursor(tc.cursor))
				if !errors.Is(err, ErrInvalidStartCursor) {
					t.Fatalf("Add() error = %v, want ErrInvalidStartCursor", err)
				}
				if !errors.Is(reg.validate(), ErrInvalidStartCursor) {
					t.Fatalf("validate() error = %v, want ErrInvalidStartCursor", reg.validate())
				}
			})
		}

		zeroCur := store.Cursor{}
		if err := NewRegistry().Add(&stubReactor{name: "dup-bad"},
			WithStartFromCursor(store.Cursor{}),
			WithStartFromCursor(zeroCur),
		); !errors.Is(err, ErrInvalidStartCursor) {
			t.Fatalf("duplicate zero cursor error = %v, want ErrInvalidStartCursor", err)
		}
	})

	t.Run("conflicting start options rejected", func(t *testing.T) {
		c1 := store.Cursor{TransactionID: 10, GlobalPosition: 20}
		c2 := store.Cursor{TransactionID: 10, GlobalPosition: 21}
		conflicts := []struct {
			name string
			opts []RegistrationOption
		}{
			{"beginning + head", []RegistrationOption{WithStartFromBeginning(), WithStartFromHead()}},
			{"head + beginning", []RegistrationOption{WithStartFromHead(), WithStartFromBeginning()}},
			{"beginning + cursor", []RegistrationOption{WithStartFromBeginning(), WithStartFromCursor(c1)}},
			{"head + cursor", []RegistrationOption{WithStartFromHead(), WithStartFromCursor(c1)}},
			{"cursor + head", []RegistrationOption{WithStartFromCursor(c1), WithStartFromHead()}},
			{"two distinct cursors", []RegistrationOption{WithStartFromCursor(c1), WithStartFromCursor(c2)}},
			{"bad cursor + head", []RegistrationOption{WithStartFromCursor(store.Cursor{}), WithStartFromHead()}},
		}
		for _, tc := range conflicts {
			t.Run(tc.name, func(t *testing.T) {
				reg := NewRegistry()
				if err := reg.Add(&stubReactor{name: "conflict"}, tc.opts...); !errors.Is(err, ErrConflictingStartPosition) {
					t.Fatalf("Add() error = %v, want ErrConflictingStartPosition", err)
				}
				if !errors.Is(reg.validate(), ErrConflictingStartPosition) {
					t.Fatalf("validate() error = %v, want ErrConflictingStartPosition", reg.validate())
				}
			})
		}
	})

	t.Run("all registration errors accumulated and surfaced on New", func(t *testing.T) {
		reg := NewRegistry()
		if err := reg.Add(&stubReactor{name: "first-bad"}, WithStartFromCursor(store.Cursor{})); !errors.Is(err, ErrInvalidStartCursor) {
			t.Fatalf("first Add() = %v, want ErrInvalidStartCursor", err)
		}
		if err := reg.Add(&stubReactor{name: "second-head"}, WithStartFromHead()); err != nil {
			t.Fatalf("second Add() = %v, want nil", err)
		}
		if err := reg.Add(&stubReactor{name: "third-conflict"}, WithStartFromHead(), WithStartFromBeginning()); !errors.Is(err, ErrConflictingStartPosition) {
			t.Fatalf("third Add() = %v, want ErrConflictingStartPosition", err)
		}

		valErr := reg.validate()
		if !errors.Is(valErr, ErrInvalidStartCursor) || !errors.Is(valErr, ErrConflictingStartPosition) {
			t.Fatalf("validate() = %v, want both ErrInvalidStartCursor and ErrConflictingStartPosition", valErr)
		}

		_, newErr := New(openStubDB(t, &stubDBState{}), &stubConsumerStore{}, reg)
		if !errors.Is(newErr, ErrInvalidStartCursor) || !errors.Is(newErr, ErrConflictingStartPosition) {
			t.Fatalf("New() error = %v, want both ErrInvalidStartCursor and ErrConflictingStartPosition", newErr)
		}

		if err := reg.record(nil); err != nil {
			t.Fatalf("record(nil) = %v, want nil", err)
		}
		var cfg registrationConfig
		cfg.recordErr(nil)
		if cfg.err != nil {
			t.Fatalf("recordErr(nil) set err = %v, want nil", cfg.err)
		}
		cfg.recordErr(ErrInvalidFailurePolicy)
		cfg.recordErr(ErrInvalidFilter)
		if !errors.Is(cfg.err, ErrInvalidFailurePolicy) || !errors.Is(cfg.err, ErrInvalidFilter) {
			t.Fatalf("cfg.err = %v, want both ErrInvalidFailurePolicy and ErrInvalidFilter", cfg.err)
		}
	})
}

func TestRegistryAddTxReactorAndApplier(t *testing.T) {
	t.Run("Add and FromHandlers infer TxReactor defaults", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			reg  *Registry
		}{
			{
				name: "Registry.Add",
				reg: func() *Registry {
					r := NewRegistry()
					if err := r.Add(&stubTxReactor{name: "orders-tx-reactor"}); err != nil {
						t.Fatalf("Add() error = %v", err)
					}
					return r
				}(),
			},
			{
				name: "FromHandlers",
				reg:  FromHandlers(&stubTxReactor{name: "orders-tx-reactor"}),
			},
			{
				name: "AddTxReactor",
				reg: func() *Registry {
					r := NewRegistry()
					if err := r.AddTxReactor(&stubTxReactor{name: "orders-tx-reactor"}); err != nil {
						t.Fatalf("AddTxReactor() error = %v", err)
					}
					return r
				}(),
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				if err := tc.reg.validate(); err != nil {
					t.Fatalf("validate() error = %v", err)
				}
				got := tc.reg.registrations[0]
				if !got.isReactor {
					t.Fatal("isReactor = false, want true")
				}
				if !got.applier.transactional() {
					t.Fatal("applier.transactional() = false, want true")
				}
				if got.applier.supportsPartialCommit() {
					t.Fatal("applier.supportsPartialCommit() = true, want false")
				}
				if got.partialCommit {
					t.Fatal("partialCommit = true, want false")
				}
				if got.policy != FailurePolicyFailFast {
					t.Fatalf("policy = %v, want FailurePolicyFailFast", got.policy)
				}
				if got.startPosition != startFromHead || got.startCursor != nil {
					t.Fatalf("start = (%v, %v), want (startFromHead, nil)", got.startPosition, got.startCursor)
				}
			})
		}
	})

	t.Run("nil untyped and typed rejected and recorded", func(t *testing.T) {
		r1 := NewRegistry()
		if err := r1.AddTxReactor(nil); !errors.Is(err, ErrNilHandler) {
			t.Fatalf("AddTxReactor(nil) error = %v, want ErrNilHandler", err)
		}
		if !errors.Is(r1.validate(), ErrNilHandler) {
			t.Fatalf("validate() error = %v, want ErrNilHandler", r1.validate())
		}

		var typedNil *stubTxReactor
		r2 := NewRegistry()
		if err := r2.AddTxReactor(typedNil); !errors.Is(err, ErrNilHandler) {
			t.Fatalf("AddTxReactor(typedNil) error = %v, want ErrNilHandler", err)
		}
		if !errors.Is(r2.validate(), ErrNilHandler) {
			t.Fatalf("validate() error = %v, want ErrNilHandler", r2.validate())
		}
	})

	t.Run("empty and whitespace names rejected", func(t *testing.T) {
		for _, badName := range []string{"", "   \t\n"} {
			r := NewRegistry()
			if err := r.AddTxReactor(&stubTxReactor{name: badName}); !errors.Is(err, ErrEmptyHandlerName) {
				t.Fatalf("AddTxReactor(%q) error = %v, want ErrEmptyHandlerName", badName, err)
			}
		}
	})

	t.Run("duplicate name across shapes rejected", func(t *testing.T) {
		r1 := NewRegistry()
		if err := r1.AddTxReactor(&stubTxReactor{name: "shared"}); err != nil {
			t.Fatalf("first AddTxReactor() error = %v", err)
		}
		if err := r1.AddReactor(&stubReactor{name: "shared"}); !errors.Is(err, ErrDuplicateHandlerName) {
			t.Fatalf("duplicate Reactor error = %v, want ErrDuplicateHandlerName", err)
		}

		r2 := NewRegistry()
		if err := r2.AddTxProjection(&stubTxProjection{name: "shared"}); err != nil {
			t.Fatalf("first AddTxProjection() error = %v", err)
		}
		if err := r2.AddTxReactor(&stubTxReactor{name: "shared"}); !errors.Is(err, ErrDuplicateHandlerName) {
			t.Fatalf("duplicate TxReactor error = %v, want ErrDuplicateHandlerName", err)
		}
	})

	t.Run("start position overrides and validation", func(t *testing.T) {
		rBegin := NewRegistry()
		if err := rBegin.AddTxReactor(&stubTxReactor{name: "begin"}, WithStartFromBeginning()); err != nil {
			t.Fatalf("WithStartFromBeginning() error = %v", err)
		}
		if got := rBegin.registrations[0]; got.startPosition != startFromBeginning || got.startCursor != nil {
			t.Fatalf("start = (%v, %v), want (startFromBeginning, nil)", got.startPosition, got.startCursor)
		}

		cur := store.Cursor{TransactionID: 7, GlobalPosition: 42}
		rCur := NewRegistry()
		if err := rCur.AddTxReactor(&stubTxReactor{name: "cursor"}, WithStartFromCursor(cur)); err != nil {
			t.Fatalf("WithStartFromCursor() error = %v", err)
		}
		if got := rCur.registrations[0]; got.startPosition != startFromCursor || got.startCursor == nil || *got.startCursor != cur {
			t.Fatalf("start = (%v, %v), want (startFromCursor, %+v)", got.startPosition, got.startCursor, cur)
		}

		if err := NewRegistry().AddTxReactor(&stubTxReactor{name: "bad-cur"}, WithStartFromCursor(store.Cursor{TransactionID: 0, GlobalPosition: 1})); !errors.Is(err, ErrInvalidStartCursor) {
			t.Fatalf("invalid cursor error = %v, want ErrInvalidStartCursor", err)
		}
		if err := NewRegistry().AddTxReactor(&stubTxReactor{name: "conflict"}, WithStartFromHead(), WithStartFromBeginning()); !errors.Is(err, ErrConflictingStartPosition) {
			t.Fatalf("conflicting start error = %v, want ErrConflictingStartPosition", err)
		}
	})

	t.Run("WithPartialBatchCommit rejected", func(t *testing.T) {
		if err := NewRegistry().AddTxReactor(&stubTxReactor{name: "no-partial"}, WithPartialBatchCommit()); !errors.Is(err, ErrUnsupportedPartialCommit) {
			t.Fatalf("WithPartialBatchCommit() error = %v, want ErrUnsupportedPartialCommit", err)
		}
	})

	t.Run("applier delivers batch in order with same non-nil tx", func(t *testing.T) {
		tx := &stubPgxTx{state: &stubDBState{}}
		handler := &stubTxReactor{name: "ordered"}
		events := []store.PersistedEvent{
			unitTestEvent(1, "Order"),
			unitTestEvent(2, "Order"),
			unitTestEvent(3, "Order"),
		}

		handled, err := newTxReactorApplier(handler).apply(context.Background(), tx, events)
		if err != nil {
			t.Fatalf("apply() error = %v", err)
		}
		if handled != len(events) {
			t.Fatalf("handled = %d, want %d", handled, len(events))
		}
		if len(handler.handled) != len(events) {
			t.Fatalf("len(handled) = %d, want %d", len(handler.handled), len(events))
		}
		for i, gotTx := range handler.txs {
			if gotTx == nil || gotTx != tx {
				t.Fatalf("txs[%d] = %v, want non-nil daemon tx", i, gotTx)
			}
			if handler.handled[i].GlobalPosition != events[i].GlobalPosition {
				t.Fatalf("handled[%d].GlobalPosition = %d, want %d", i, handler.handled[i].GlobalPosition, events[i].GlobalPosition)
			}
		}
	})

	t.Run("applier fails mid-batch without partialApplyFailure and preserves errors.Is and Permanent", func(t *testing.T) {
		sentinel := errors.New("bad row")
		permErr := failure.Permanent(sentinel)
		handler := &stubTxReactor{
			name:    "mid-fail",
			errByID: map[int64]error{2: permErr},
		}
		events := []store.PersistedEvent{
			unitTestEvent(1, "Order"),
			unitTestEvent(2, "Order"),
			unitTestEvent(3, "Order"),
		}

		handled, err := newTxReactorApplier(handler).apply(context.Background(), &stubPgxTx{state: &stubDBState{}}, events)
		if handled != 1 {
			t.Fatalf("handled = %d, want 1", handled)
		}
		if err == nil {
			t.Fatal("apply() error = nil, want non-nil")
		}
		var pf *partialApplyFailure
		if errors.As(err, &pf) {
			t.Fatalf("apply() returned *partialApplyFailure (%v), want plain wrapped error", pf)
		}
		if !errors.Is(err, sentinel) {
			t.Fatalf("errors.Is(err, sentinel) = false for %v", err)
		}
		if !failure.IsPermanent(err) {
			t.Fatalf("failure.IsPermanent(err) = false for %v", err)
		}
	})

	t.Run("filters skip non-matching events for TxReactor", func(t *testing.T) {
		handler := &stubTxReactor{name: "filtered-tx-reactor"}
		reg := NewRegistry()
		if err := reg.AddTxReactor(handler, OnStreamTypes("Order"), OnEventTypes("OrderPlaced")); err != nil {
			t.Fatalf("AddTxReactor() error = %v", err)
		}
		events := []store.PersistedEvent{
			{GlobalPosition: 1, StreamType: "Order", EventType: "OrderPlaced"},
			{GlobalPosition: 2, StreamType: "Order", EventType: "OrderCancelled"},
			{GlobalPosition: 3, StreamType: "User", EventType: "OrderPlaced"},
		}
		handled, err := reg.registrations[0].applier.apply(context.Background(), &stubPgxTx{state: &stubDBState{}}, events)
		if err != nil {
			t.Fatalf("apply() error = %v", err)
		}
		if handled != 1 {
			t.Fatalf("handled = %d, want 1", handled)
		}
		if len(handler.handled) != 1 || handler.handled[0].GlobalPosition != 1 {
			t.Fatalf("handled = %+v, want only pos 1", handler.handled)
		}
		if !reg.registrations[0].applier.transactional() || reg.registrations[0].applier.supportsPartialCommit() {
			t.Fatal("filtered TxReactor applier lost transactional/non-partial properties")
		}
	})
}

func TestRegistryStrictOptionValidation(t *testing.T) {
	t.Run("rejects nil option", func(t *testing.T) {
		r := NewRegistry()
		if err := r.Add(&stubTxProjection{name: "p"}, nil); !errors.Is(err, ErrNilOption) {
			t.Fatalf("Add(nil opt) error = %v, want ErrNilOption", err)
		}
	})

	t.Run("rejects unknown failure policy", func(t *testing.T) {
		r := NewRegistry()
		if err := r.Add(&stubTxProjection{name: "p"}, WithFailurePolicy(FailurePolicy(99))); !errors.Is(err, ErrInvalidFailurePolicy) {
			t.Fatalf("Add(invalid policy) error = %v, want ErrInvalidFailurePolicy", err)
		}
	})

	t.Run("rejects empty blank and repeated OnStreamTypes", func(t *testing.T) {
		cases := []struct {
			name string
			opts []RegistrationOption
		}{
			{name: "zero args", opts: []RegistrationOption{OnStreamTypes()}},
			{name: "empty string", opts: []RegistrationOption{OnStreamTypes("")}},
			{name: "whitespace string", opts: []RegistrationOption{OnStreamTypes("Order", "  \t ")}},
			{name: "repeated call", opts: []RegistrationOption{OnStreamTypes("Order"), OnStreamTypes("Invoice")}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				r := NewRegistry()
				if err := r.Add(&stubTxProjection{name: "p"}, tc.opts...); !errors.Is(err, ErrInvalidFilter) {
					t.Fatalf("Add() error = %v, want ErrInvalidFilter", err)
				}
			})
		}
	})

	t.Run("rejects empty blank and repeated OnEventTypes", func(t *testing.T) {
		cases := []struct {
			name string
			opts []RegistrationOption
		}{
			{name: "zero args", opts: []RegistrationOption{OnEventTypes()}},
			{name: "empty string", opts: []RegistrationOption{OnEventTypes("")}},
			{name: "whitespace string", opts: []RegistrationOption{OnEventTypes("Created", "\n")}},
			{name: "repeated call", opts: []RegistrationOption{OnEventTypes("Created"), OnEventTypes("Updated")}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				r := NewRegistry()
				if err := r.Add(&stubTxProjection{name: "p"}, tc.opts...); !errors.Is(err, ErrInvalidFilter) {
					t.Fatalf("Add() error = %v, want ErrInvalidFilter", err)
				}
			})
		}
	})
}
