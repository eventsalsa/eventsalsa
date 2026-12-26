package trace_test

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"testing"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/choreo/trace"
	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/persistence"
)

type sampleState struct {
	id    string
	count int
}

type sampleCreated struct{ id string }
type sampleAdded struct{ delta int }

func sampleEventName(ev any) string {
	switch ev.(type) {
	case sampleCreated:
		return "SampleCreated"
	case sampleAdded:
		return "SampleAdded"
	default:
		return ""
	}
}

func execViaHandler[S, E any](
	ctx context.Context,
	adapter persistence.Adapter[S, E],
	id string,
	decide func(S) ([]E, error),
) error {
	h := persistence.MustNewCommandHandler(
		adapter,
		func(target string) string { return target },
		func(state S, _ string) ([]E, error) { return decide(state) },
	)
	return h.Handle(ctx, id)
}

func TestWrapStateAdapter_ValidationParityWithNilRecorder(t *testing.T) {
	t.Parallel()

	validInner := persistence.NewAdapter[sampleState, any](func(_ context.Context, _ string, decide func(sampleState) ([]any, error)) error {
		_, err := decide(sampleState{id: "s-1"})
		return err
	})
	erroredInner := persistence.FromStateRepository[sampleState, any](nil, persistence.Decider[sampleState, any]{
		Initial: func(id string) sampleState { return sampleState{id: id} },
		Evolve:  func(s sampleState, _ any) sampleState { return s },
	})

	rec, err := choreo.NewRecorder()
	if err != nil {
		t.Fatalf("NewRecorder: %v", err)
	}

	for _, recorder := range []*choreo.Recorder{rec, nil} {
		label := "with_rec"
		if recorder == nil {
			label = "nil_rec"
		}
		t.Run(label, func(t *testing.T) {
			t.Parallel()

			cases := []struct {
				name  string
				bc    string
				inner persistence.Adapter[sampleState, any]
				opts  []trace.StateAdapterOption[any]
			}{
				{name: "empty bc", bc: "", inner: validInner},
				{name: "blank bc", bc: "  \t ", inner: validInner},
				{name: "zero inner adapter", bc: "orders", inner: persistence.Adapter[sampleState, any]{}},
				{name: "errored inner adapter", bc: "orders", inner: erroredInner},
				{name: "nil option", bc: "orders", inner: validInner, opts: []trace.StateAdapterOption[any]{nil}},
				{name: "nil event namer", bc: "orders", inner: validInner, opts: []trace.StateAdapterOption[any]{trace.WithStateEventNamer[any](nil)}},
				{name: "nil metadata callback", bc: "orders", inner: validInner, opts: []trace.StateAdapterOption[any]{trace.WithStateEventMetadata[any](nil)}},
				{name: "nil inline projections callback", bc: "orders", inner: validInner, opts: []trace.StateAdapterOption[any]{trace.WithStateInlineProjections[any](nil)}},
			}
			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					t.Parallel()
					if _, wrapErr := trace.WrapStateAdapter(recorder, tc.bc, tc.inner, tc.opts...); wrapErr == nil {
						t.Fatalf("expected error for %s (%s), got nil", label, tc.name)
					}
				})
			}
		})
	}

	t.Run("nil recorder passes through valid inner", func(t *testing.T) {
		t.Parallel()
		var invoked bool
		inner := persistence.NewAdapter[sampleState, any](func(ctx context.Context, id string, decide func(sampleState) ([]any, error)) error {
			invoked = true
			if _, ok := trace.StateEventContext(ctx, "SampleCreated"); ok {
				t.Fatal("expected no StateEventContext carrier when rec is nil")
			}
			evs, dErr := decide(sampleState{id: id})
			if dErr != nil || len(evs) != 1 {
				t.Fatalf("unexpected decide result: %v, %v", evs, dErr)
			}
			return nil
		})
		wrapped, wErr := trace.WrapStateAdapter(nil, "orders", inner, trace.WithStateEventNamer(sampleEventName))
		if wErr != nil {
			t.Fatalf("WrapStateAdapter(nil): %v", wErr)
		}
		if err := execViaHandler(context.Background(), wrapped, "s-1", func(sampleState) ([]any, error) {
			return []any{sampleCreated{id: "s-1"}}, nil
		}); err != nil {
			t.Fatalf("Exec: %v", err)
		}
		if !invoked {
			t.Fatal("expected inner adapter to be invoked")
		}
	})
}

func TestWrapStateAdapter_RuntimeOptionErrorsFailLoudly(t *testing.T) {
	t.Parallel()

	inner := persistence.NewAdapter[sampleState, any](func(_ context.Context, id string, decide func(sampleState) ([]any, error)) error {
		_, err := decide(sampleState{id: id})
		return err
	})

	for _, tc := range []struct {
		name string
		opts []trace.StateAdapterOption[any]
	}{
		{
			name: "empty event name",
			opts: []trace.StateAdapterOption[any]{
				trace.WithStateEventNamer(func(any) string { return "   " }),
			},
		},
		{
			name: "empty projection name",
			opts: []trace.StateAdapterOption[any]{
				trace.WithStateEventNamer(sampleEventName),
				trace.WithStateInlineProjections(func(_, _ string, _ any) []trace.ProjectionStep {
					return []trace.ProjectionStep{{Name: "", ReadModel: "orders.summary"}}
				}),
			},
		},
		{
			name: "empty projection readModel",
			opts: []trace.StateAdapterOption[any]{
				trace.WithStateEventNamer(sampleEventName),
				trace.WithStateInlineProjections(func(_, _ string, _ any) []trace.ProjectionStep {
					return []trace.ProjectionStep{{Name: "summary", ReadModel: "  "}}
				}),
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rec, err := choreo.NewRecorder()
			if err != nil {
				t.Fatalf("NewRecorder: %v", err)
			}
			wrapped, err := trace.WrapStateAdapter(rec, "orders", inner, tc.opts...)
			if err != nil {
				t.Fatalf("WrapStateAdapter: %v", err)
			}
			execErr := execViaHandler(context.Background(), wrapped, "s-1", func(sampleState) ([]any, error) {
				return []any{sampleCreated{id: "s-1"}}, nil
			})
			if execErr == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
			if got := len(rec.RawNodes()); got != 0 {
				t.Fatalf("expected 0 nodes after validation failure, got %d", got)
			}
		})
	}
}

func TestWrapStateAdapter_MultiEventOutboxAndInlineProjections(t *testing.T) {
	t.Parallel()

	rec, err := choreo.NewRecorder()
	if err != nil {
		t.Fatalf("NewRecorder: %v", err)
	}

	var (
		createdID string
		added1ID  string
		added2ID  string
	)
	inner := persistence.NewAdapter[sampleState, any](func(ctx context.Context, id string, decide func(sampleState) ([]any, error)) error {
		evs, dErr := decide(sampleState{id: id})
		if dErr != nil {
			return dErr
		}
		if len(evs) != 3 {
			return fmt.Errorf("expected 3 events, got %d", len(evs))
		}
		// Nothing may be flushed to rec before inner.Exec returns nil.
		if got := len(rec.RawNodes()); got != 0 {
			return fmt.Errorf("expected 0 nodes in rec before commit, got %d", got)
		}

		// Unique event name returns the same TraceState idempotently.
		cCtx1, ok := trace.StateEventContext(ctx, "SampleCreated")
		if !ok {
			return errors.New("missing SampleCreated event context")
		}
		cCtx2, ok := trace.StateEventContext(ctx, "SampleCreated")
		if !ok {
			return errors.New("expected repeated lookup for unique event name to succeed")
		}
		st1, _ := choreo.TraceStateFromContext(cCtx1)
		st2, _ := choreo.TraceStateFromContext(cCtx2)
		if st1.CurrentStepID == "" || st1.CurrentStepID != st2.CurrentStepID {
			return fmt.Errorf("expected stable unique stepID, got %q vs %q", st1.CurrentStepID, st2.CurrentStepID)
		}
		createdID = st1.CurrentStepID

		// Duplicate event names advance sequentially and exhaust cleanly.
		a1Ctx, ok := trace.StateEventContext(ctx, "SampleAdded")
		if !ok {
			return errors.New("missing first SampleAdded context")
		}
		a2Ctx, ok := trace.StateEventContext(ctx, "SampleAdded")
		if !ok {
			return errors.New("missing second SampleAdded context")
		}
		if _, exhaustedOK := trace.StateEventContext(ctx, "SampleAdded"); exhaustedOK {
			return errors.New("expected third SampleAdded lookup to report false")
		}
		a1St, _ := choreo.TraceStateFromContext(a1Ctx)
		a2St, _ := choreo.TraceStateFromContext(a2Ctx)
		added1ID = a1St.CurrentStepID
		added2ID = a2St.CurrentStepID
		if added1ID == "" || added2ID == "" || added1ID == added2ID {
			return fmt.Errorf("expected distinct duplicate step IDs, got %q and %q", added1ID, added2ID)
		}

		// Unknown / blank / nil-ctx lookups return false without mutating ctx.
		if _, ok := trace.StateEventContext(ctx, "DoesNotExist"); ok {
			return errors.New("expected false for unknown event name")
		}
		if _, ok := trace.StateEventContext(ctx, "  "); ok {
			return errors.New("expected false for blank event name")
		}
		if gotCtx, ok := trace.StateEventContext(nil, "SampleCreated"); ok || gotCtx != nil { //nolint:staticcheck // explicit nil ctx guard
			return errors.New("expected (nil, false) for nil ctx")
		}
		if _, ok := trace.StateEventContext(context.Background(), "SampleCreated"); ok {
			return errors.New("expected false for untraced ctx")
		}

		if _, exists := rec.LookupTraceState("evt:" + createdID); exists {
			return errors.New("evtKey must not be bound in rec before commit")
		}
		return nil
	})

	wrapped, err := trace.WrapStateAdapter(
		rec,
		"samples",
		inner,
		trace.WithStateEventNamer(sampleEventName),
		trace.WithStateEventMetadata(func(id string, _ any) map[string]any {
			return map[string]any{"sampleID": id}
		}),
		trace.WithStateInlineProjections(func(id, evName string, _ any) []trace.ProjectionStep {
			if evName != "SampleCreated" {
				return nil
			}
			return []trace.ProjectionStep{{
				Name:      "sample_summaries",
				ReadModel: "samples.sample_summaries",
				Operation: "upsert",
				Metadata:  map[string]any{"sampleID": id},
			}}
		}),
	)
	if err != nil {
		t.Fatalf("WrapStateAdapter: %v", err)
	}

	rootCtx := choreo.WithTraceState(context.Background(), choreo.TraceState{
		TraceID:       "trace-multi",
		CurrentStepID: "cmd-root",
		FlowKey:       "multi-event",
	})
	if err := execViaHandler(rootCtx, wrapped, "s-42", func(sampleState) ([]any, error) {
		return []any{sampleCreated{id: "s-42"}, sampleAdded{delta: 2}, sampleAdded{delta: 5}}, nil
	}); err != nil {
		t.Fatalf("Exec: %v", err)
	}

	nodes := rec.RawNodes()
	if len(nodes) != 4 {
		t.Fatalf("got %d raw nodes, want 4 (3 events + 1 inline projection): %+v", len(nodes), nodes)
	}

	var projCount int
	eventIDs := make(map[string]choreo.RawNode)
	for _, n := range nodes {
		if n.TraceID != "trace-multi" || n.FlowKey != "multi-event" || n.BC != "samples" {
			t.Fatalf("unexpected trace/flow/bc on node %+v", n)
		}
		switch n.Kind {
		case choreo.KindEvent:
			if n.ParentID != "cmd-root" {
				t.Fatalf("event %s parentID = %q, want cmd-root", n.Name, n.ParentID)
			}
			if n.Metadata["sampleID"] != "s-42" {
				t.Fatalf("event %s missing sampleID metadata: %+v", n.Name, n.Metadata)
			}
			eventIDs[n.ID] = n
			if _, ok := rec.LookupTraceState("evt:" + n.ID); !ok {
				t.Fatalf("expected evtKey binding for %s after commit", n.ID)
			}
		case choreo.KindProjection:
			projCount++
			if n.ParentID != createdID {
				t.Fatalf("projection parentID = %q, want %q", n.ParentID, createdID)
			}
			if n.Delivery != choreo.DeliveryInline || n.ReadModel != "samples.sample_summaries" {
				t.Fatalf("unexpected projection node: %+v", n)
			}
		default:
			t.Fatalf("unexpected node kind: %+v", n)
		}
	}
	if projCount != 1 {
		t.Fatalf("projection count = %d, want 1", projCount)
	}
	for _, id := range []string{createdID, added1ID, added2ID} {
		if _, ok := eventIDs[id]; !ok {
			t.Fatalf("expected pre-minted event ID %q in flushed nodes", id)
		}
	}
}

func TestWrapStateAdapter_RollbackRetryPanicAndNoop(t *testing.T) {
	t.Parallel()

	t.Run("rollback error discards buffered spans", func(t *testing.T) {
		t.Parallel()
		rec, err := choreo.NewRecorder()
		if err != nil {
			t.Fatalf("NewRecorder: %v", err)
		}
		var preMintedID string
		rollbackErr := errors.New("tx rollback")
		inner := persistence.NewAdapter[sampleState, any](func(ctx context.Context, id string, decide func(sampleState) ([]any, error)) error {
			if _, dErr := decide(sampleState{id: id}); dErr != nil {
				return dErr
			}
			if evCtx, ok := trace.StateEventContext(ctx, "SampleCreated"); ok {
				st, _ := choreo.TraceStateFromContext(evCtx)
				preMintedID = st.CurrentStepID
			}
			return rollbackErr
		})
		wrapped, err := trace.WrapStateAdapter(rec, "samples", inner,
			trace.WithStateEventNamer(sampleEventName),
			trace.WithStateInlineProjections(func(_, _ string, _ any) []trace.ProjectionStep {
				return []trace.ProjectionStep{{Name: "p", ReadModel: "samples.p"}}
			}),
		)
		if err != nil {
			t.Fatalf("WrapStateAdapter: %v", err)
		}
		if err := execViaHandler(context.Background(), wrapped, "s-1", func(sampleState) ([]any, error) {
			return []any{sampleCreated{id: "s-1"}}, nil
		}); !errors.Is(err, rollbackErr) {
			t.Fatalf("err = %v, want %v", err, rollbackErr)
		}
		if got := len(rec.RawNodes()); got != 0 {
			t.Fatalf("expected 0 ghost spans after rollback, got %d", got)
		}
		if preMintedID == "" {
			t.Fatal("expected preMintedID to be visible inside failed tx")
		}
		if _, ok := rec.LookupTraceState("evt:" + preMintedID); ok {
			t.Fatal("expected rolled-back evtKey not to be bound")
		}
	})

	t.Run("retry attempt 1 fails then attempt 2 commits single span set", func(t *testing.T) {
		t.Parallel()
		rec, err := choreo.NewRecorder()
		if err != nil {
			t.Fatalf("NewRecorder: %v", err)
		}
		var (
			attempt   int
			attemptID [2]string
		)
		inner := persistence.NewAdapter[sampleState, any](func(ctx context.Context, id string, decide func(sampleState) ([]any, error)) error {
			attempt++
			if _, dErr := decide(sampleState{id: id}); dErr != nil {
				return dErr
			}
			if evCtx, ok := trace.StateEventContext(ctx, "SampleCreated"); ok {
				st, _ := choreo.TraceStateFromContext(evCtx)
				attemptID[attempt-1] = st.CurrentStepID
			}
			if attempt == 1 {
				return persistence.ErrConcurrencyConflict
			}
			return nil
		})
		wrapped, err := trace.WrapStateAdapter(rec, "samples", inner,
			trace.WithStateEventNamer(sampleEventName),
			trace.WithStateInlineProjections(func(_, _ string, _ any) []trace.ProjectionStep {
				return []trace.ProjectionStep{{Name: "p", ReadModel: "samples.p"}}
			}),
		)
		if err != nil {
			t.Fatalf("WrapStateAdapter: %v", err)
		}
		retryMW, err := command.RetryMiddleware(command.RetryConfig{
			MaxAttempts: 2,
			RetryIf:     func(e error) bool { return errors.Is(e, persistence.ErrConcurrencyConflict) },
		})
		if err != nil {
			t.Fatalf("RetryMiddleware: %v", err)
		}
		bus, err := command.NewBus(command.WithMiddleware(retryMW))
		if err != nil {
			t.Fatalf("NewBus: %v", err)
		}
		type createCmd struct{ id string }
		h := persistence.MustNewCommandHandler(wrapped, func(c createCmd) string { return c.id }, func(_ sampleState, c createCmd) ([]any, error) {
			return []any{sampleCreated(c)}, nil
		})
		if err := command.Register(bus, h); err != nil {
			t.Fatalf("Register: %v", err)
		}
		if err := bus.Dispatch(context.Background(), createCmd{id: "s-retry"}); err != nil {
			t.Fatalf("Dispatch: %v", err)
		}
		nodes := rec.RawNodes()
		if len(nodes) != 2 {
			t.Fatalf("expected exactly 2 spans (1 event + 1 inline projection), got %d: %+v", len(nodes), nodes)
		}
		if attemptID[0] == "" || attemptID[1] == "" || attemptID[0] == attemptID[1] {
			t.Fatalf("expected distinct attempt IDs, got %v", attemptID)
		}
		if _, ok := rec.LookupTraceState("evt:" + attemptID[0]); ok {
			t.Fatal("failed attempt 1 evtKey must not be bound")
		}
		if _, ok := rec.LookupTraceState("evt:" + attemptID[1]); !ok {
			t.Fatal("committed attempt 2 evtKey must be bound")
		}
	})

	t.Run("internal retry inside single Exec keeps only latest decide", func(t *testing.T) {
		t.Parallel()
		rec, err := choreo.NewRecorder()
		if err != nil {
			t.Fatalf("NewRecorder: %v", err)
		}
		var firstID, secondID string
		inner := persistence.NewAdapter[sampleState, any](func(ctx context.Context, _ string, decide func(sampleState) ([]any, error)) error {
			if _, dErr := decide(sampleState{id: "s-1", count: 0}); dErr != nil {
				return dErr
			}
			if evCtx, ok := trace.StateEventContext(ctx, "SampleCreated"); ok {
				st, _ := choreo.TraceStateFromContext(evCtx)
				firstID = st.CurrentStepID
			}
			if _, dErr := decide(sampleState{id: "s-1", count: 1}); dErr != nil {
				return dErr
			}
			if evCtx, ok := trace.StateEventContext(ctx, "SampleAdded"); ok {
				st, _ := choreo.TraceStateFromContext(evCtx)
				secondID = st.CurrentStepID
			}
			if _, ok := trace.StateEventContext(ctx, "SampleCreated"); ok {
				return errors.New("stale SampleCreated context remained after internal retry")
			}
			return nil
		})
		wrapped, err := trace.WrapStateAdapter(rec, "samples", inner, trace.WithStateEventNamer(sampleEventName))
		if err != nil {
			t.Fatalf("WrapStateAdapter: %v", err)
		}
		if err := execViaHandler(context.Background(), wrapped, "s-1", func(st sampleState) ([]any, error) {
			if st.count == 0 {
				return []any{sampleCreated{id: st.id}}, nil
			}
			return []any{sampleAdded{delta: 3}}, nil
		}); err != nil {
			t.Fatalf("Exec: %v", err)
		}
		nodes := rec.RawNodes()
		if len(nodes) != 1 || nodes[0].ID != secondID || nodes[0].Name != "SampleAdded" {
			t.Fatalf("expected only second decide span %q, got %+v", secondID, nodes)
		}
		if _, ok := rec.LookupTraceState("evt:" + firstID); ok {
			t.Fatal("stale firstID must not be bound")
		}
	})

	t.Run("panic after decide propagates and discards spans", func(t *testing.T) {
		t.Parallel()
		rec, err := choreo.NewRecorder()
		if err != nil {
			t.Fatalf("NewRecorder: %v", err)
		}
		inner := persistence.NewAdapter[sampleState, any](func(_ context.Context, id string, decide func(sampleState) ([]any, error)) error {
			if _, dErr := decide(sampleState{id: id}); dErr != nil {
				return dErr
			}
			panic("boom after decide")
		})
		wrapped, err := trace.WrapStateAdapter(rec, "samples", inner, trace.WithStateEventNamer(sampleEventName))
		if err != nil {
			t.Fatalf("WrapStateAdapter: %v", err)
		}
		var recovered any
		func() {
			defer func() { recovered = recover() }()
			if execErr := execViaHandler(context.Background(), wrapped, "s-panic", func(sampleState) ([]any, error) {
				return []any{sampleCreated{id: "s-panic"}}, nil
			}); execErr != nil {
				t.Errorf("unexpected error before panic: %v", execErr)
			}
		}()
		if recovered != "boom after decide" {
			t.Fatalf("recovered = %v, want boom after decide", recovered)
		}
		if got := len(rec.RawNodes()); got != 0 {
			t.Fatalf("expected 0 spans after panic, got %d", got)
		}
	})

	t.Run("zero-event decision emits zero spans", func(t *testing.T) {
		t.Parallel()
		rec, err := choreo.NewRecorder()
		if err != nil {
			t.Fatalf("NewRecorder: %v", err)
		}
		inner := persistence.NewAdapter[sampleState, any](func(ctx context.Context, id string, decide func(sampleState) ([]any, error)) error {
			if _, dErr := decide(sampleState{id: id}); dErr != nil {
				return dErr
			}
			if _, ok := trace.StateEventContext(ctx, "SampleCreated"); ok {
				return errors.New("unexpected event context for zero-event decision")
			}
			return nil
		})
		wrapped, err := trace.WrapStateAdapter(rec, "samples", inner, trace.WithStateEventNamer(sampleEventName))
		if err != nil {
			t.Fatalf("WrapStateAdapter: %v", err)
		}
		if err := execViaHandler(context.Background(), wrapped, "s-noop", func(sampleState) ([]any, error) {
			return nil, nil
		}); err != nil {
			t.Fatalf("Exec: %v", err)
		}
		if got := len(rec.RawNodes()); got != 0 {
			t.Fatalf("expected 0 spans for noop, got %d", got)
		}
	})

	t.Run("internal retry to zero-event no-op clears buffered spans", func(t *testing.T) {
		t.Parallel()
		rec, err := choreo.NewRecorder()
		if err != nil {
			t.Fatalf("NewRecorder: %v", err)
		}
		var firstID string
		inner := persistence.NewAdapter[sampleState, any](func(ctx context.Context, _ string, decide func(sampleState) ([]any, error)) error {
			if _, dErr := decide(sampleState{id: "s-1", count: 0}); dErr != nil {
				return dErr
			}
			evCtx, ok := trace.StateEventContext(ctx, "SampleCreated")
			if !ok {
				return errors.New("expected SampleCreated context on attempt 1")
			}
			st, _ := choreo.TraceStateFromContext(evCtx)
			firstID = st.CurrentStepID

			if _, dErr := decide(sampleState{id: "s-1", count: 1}); dErr != nil {
				return dErr
			}
			if _, ok := trace.StateEventContext(ctx, "SampleCreated"); ok {
				return errors.New("stale SampleCreated context remained after retry to no-op")
			}
			return nil
		})
		wrapped, err := trace.WrapStateAdapter(rec, "samples", inner, trace.WithStateEventNamer(sampleEventName))
		if err != nil {
			t.Fatalf("WrapStateAdapter: %v", err)
		}
		if err := execViaHandler(context.Background(), wrapped, "s-1", func(st sampleState) ([]any, error) {
			if st.count == 0 {
				return []any{sampleCreated{id: st.id}}, nil
			}
			return nil, nil
		}); err != nil {
			t.Fatalf("Handle: %v", err)
		}
		if got := len(rec.RawNodes()); got != 0 {
			t.Fatalf("expected 0 spans after retry to no-op, got %d", got)
		}
		if _, ok := rec.LookupTraceState("evt:" + firstID); ok {
			t.Fatal("stale firstID must not be bound")
		}
	})

	t.Run("Goexit after decide discards buffered spans", func(t *testing.T) {
		t.Parallel()
		rec, err := choreo.NewRecorder()
		if err != nil {
			t.Fatalf("NewRecorder: %v", err)
		}
		var preMintedID string
		inner := persistence.NewAdapter[sampleState, any](func(ctx context.Context, id string, decide func(sampleState) ([]any, error)) error {
			if _, dErr := decide(sampleState{id: id}); dErr != nil {
				return dErr
			}
			if evCtx, ok := trace.StateEventContext(ctx, "SampleCreated"); ok {
				st, _ := choreo.TraceStateFromContext(evCtx)
				preMintedID = st.CurrentStepID
			}
			runtime.Goexit()
			return nil
		})
		wrapped, err := trace.WrapStateAdapter(rec, "samples", inner, trace.WithStateEventNamer(sampleEventName))
		if err != nil {
			t.Fatalf("WrapStateAdapter: %v", err)
		}
		done := make(chan struct{})
		go func() {
			defer close(done)
			if handleErr := execViaHandler(context.Background(), wrapped, "s-goexit", func(sampleState) ([]any, error) {
				return []any{sampleCreated{id: "s-goexit"}}, nil
			}); handleErr != nil {
				t.Errorf("unexpected error instead of Goexit: %v", handleErr)
			}
		}()
		<-done
		if preMintedID == "" {
			t.Fatal("expected preMintedID to be visible before Goexit")
		}
		if got := len(rec.RawNodes()); got != 0 {
			t.Fatalf("expected 0 spans after Goexit, got %d", got)
		}
		if _, ok := rec.LookupTraceState("evt:" + preMintedID); ok {
			t.Fatal("aborted evtKey must not be bound after Goexit")
		}
	})
}

func TestWrapStateAdapter_ConcurrentExecRaceFree(t *testing.T) {
	t.Parallel()

	rec, err := choreo.NewRecorder()
	if err != nil {
		t.Fatalf("NewRecorder: %v", err)
	}
	inner := persistence.NewAdapter[sampleState, any](func(ctx context.Context, id string, decide func(sampleState) ([]any, error)) error {
		if _, dErr := decide(sampleState{id: id}); dErr != nil {
			return dErr
		}
		if _, ok := trace.StateEventContext(ctx, "SampleCreated"); !ok {
			return errors.New("missing carrier in concurrent Exec")
		}
		return nil
	})
	wrapped, err := trace.WrapStateAdapter(rec, "samples", inner, trace.WithStateEventNamer(sampleEventName))
	if err != nil {
		t.Fatalf("WrapStateAdapter: %v", err)
	}

	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := range workers {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			id := fmt.Sprintf("s-%d", idx)
			ctx := choreo.WithTraceState(context.Background(), choreo.TraceState{
				TraceID: fmt.Sprintf("t-%d", idx),
				FlowKey: "concurrent",
			})
			errs <- execViaHandler(ctx, wrapped, id, func(sampleState) ([]any, error) {
				return []any{sampleCreated{id: id}}, nil
			})
		}(i)
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		if e != nil {
			t.Fatalf("concurrent Exec error: %v", e)
		}
	}
	if got := len(rec.RawNodes()); got != workers {
		t.Fatalf("got %d nodes, want %d", got, workers)
	}
}
