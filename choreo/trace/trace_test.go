package trace_test

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/choreo/trace"
	"eventsalsa.dev/consumer"
	"eventsalsa.dev/cqrs"
	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/persistence"
	cqrspostgres "eventsalsa.dev/cqrs/persistence/postgres"
	"eventsalsa.dev/store"
)

type placeOrderCmd struct{ OrderID string }

type fakeEventStore struct {
	mu       sync.Mutex
	appended []store.Event
}

func (f *fakeEventStore) Append(
	_ context.Context,
	_ pgx.Tx,
	_ store.ExpectedVersion,
	events []store.Event,
) (store.AppendResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	persisted := make([]store.PersistedEvent, len(events))
	positions := make([]int64, len(events))
	for i := range events {
		ev := &events[i]
		id := ev.EventID
		if id == uuid.Nil() {
			id = uuid.New()
		}
		cp := *ev
		f.appended = append(f.appended, cp)
		persisted[i] = store.PersistedEvent{
			StreamType:     ev.StreamType,
			StreamID:       ev.StreamID,
			EventID:        id,
			EventType:      ev.EventType,
			EventVersion:   ev.EventVersion,
			Payload:        ev.Payload,
			Metadata:       ev.Metadata,
			TraceID:        ev.TraceID,
			CausationID:    ev.CausationID,
			GlobalPosition: int64(len(f.appended)),
			StreamVersion:  int64(i + 1),
			TransactionID:  100 + uint64(len(f.appended)),
		}
		positions[i] = persisted[i].GlobalPosition
	}
	return store.AppendResult{
		Events:          persisted,
		GlobalPositions: positions,
	}, nil
}

func (f *fakeEventStore) ReadStream(
	_ context.Context,
	_ pgx.Tx,
	streamType, streamID string,
	_, _ *int64,
) (store.Stream, error) {
	return store.Stream{StreamType: streamType, StreamID: streamID}, nil
}

type fakeInlineProj struct{}

func (*fakeInlineProj) Name() string { return "order_summary" }

//nolint:gocritic // interface method signature requires value store.PersistedEvent
func (*fakeInlineProj) Handle(_ context.Context, _ pgx.Tx, _ store.PersistedEvent) error {
	return nil
}

func TestCommandStoreAndInlineProjectionTracing(t *testing.T) {
	t.Parallel()

	rec, err := choreo.NewRecorder()
	if err != nil {
		t.Fatalf("NewRecorder: %v", err)
	}
	rawStore := &fakeEventStore{}
	wrappedStore := trace.WrapEventStore(rec, "ordering", rawStore)
	inlineProj, err := trace.WrapInlineProjection(rec, "ordering", "ordering.order_summaries", &fakeInlineProj{})
	if err != nil {
		t.Fatalf("WrapInlineProjection: %v", err)
	}

	obsMW, err := command.ObservabilityMiddleware()
	if err != nil {
		t.Fatalf("ObservabilityMiddleware: %v", err)
	}
	traceMW, err := trace.CommandMiddleware(rec, "ordering")
	if err != nil {
		t.Fatalf("CommandMiddleware: %v", err)
	}
	bus, err := command.NewBus(
		command.WithMiddleware(
			obsMW,
			traceMW,
		),
	)
	if err != nil {
		t.Fatalf("NewBus: %v", err)
	}

	command.MustRegister(bus, command.Func[placeOrderCmd](func(ctx context.Context, cmd placeOrderCmd) error {
		obs, _ := cqrs.ObservabilityFromContext(ctx)
		if obs.CommandID == "" || obs.TraceID == "" {
			return errors.New("expected ObservabilityMetadata on ctx")
		}
		origMeta := []byte(`{"origin":"app"}`)
		res, appendErr := wrappedStore.Append(ctx, nil, store.NoStream(), []store.Event{
			{
				StreamType:   "Order",
				StreamID:     cmd.OrderID,
				EventID:      uuid.New(),
				EventType:    "OrderPlaced",
				EventVersion: 1,
				Payload:      []byte(`{}`),
				Metadata:     origMeta,
				TraceID:      store.NullString{String: obs.TraceID, Valid: true},
				CausationID:  store.NullString{String: obs.CommandID, Valid: true},
			},
		})
		if appendErr != nil {
			return appendErr
		}
		return inlineProj.Handle(ctx, nil, res.Events[0])
	}))

	flowCtx := choreo.WithFlowKey(context.Background(), "happy")
	if dispErr := bus.Dispatch(flowCtx, placeOrderCmd{OrderID: "ord-1"}); dispErr != nil {
		t.Fatalf("Dispatch: %v", dispErr)
	}

	// Verify store.Event.Metadata JSON was never modified.
	if len(rawStore.appended) != 1 || string(rawStore.appended[0].Metadata) != `{"origin":"app"}` {
		t.Fatalf("expected unmodified store event metadata, got %+v", rawStore.appended)
	}

	// Confirm WrapEventStore delegates store.StreamReader transparently.
	sr, ok := wrappedStore.(store.StreamReader)
	if !ok {
		t.Fatal("expected WrapEventStore to implement store.StreamReader when inner does")
	}
	st, srErr := sr.ReadStream(context.Background(), nil, "Order", "ord-1", nil, nil)
	if srErr != nil || st.StreamID != "ord-1" {
		t.Fatalf("ReadStream delegation failed: stream=%+v err=%v", st, srErr)
	}

	snap, err := rec.Compile()
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	if len(snap.Nodes) != 3 {
		b, marshalErr := json.MarshalIndent(snap, "", "  ")
		if marshalErr != nil {
			t.Fatalf("expected 3 nodes, got %d (marshal err: %v)", len(snap.Nodes), marshalErr)
		}
		t.Fatalf("expected 3 nodes (command, event, projection), got %d:\n%s", len(snap.Nodes), b)
	}
	if snap.Nodes[0].Kind != choreo.KindCommand || snap.Nodes[0].ParentID != "" || snap.Nodes[0].FlowKey != "happy" {
		t.Fatalf("expected root command under flow happy, got %+v", snap.Nodes[0])
	}
}

func TestCommandMiddleware_RecordsRejection(t *testing.T) {
	t.Parallel()

	rec, err := choreo.NewRecorder()
	if err != nil {
		t.Fatalf("NewRecorder: %v", err)
	}
	domainErr := errors.New("insufficient inventory")
	obsMW, err := command.ObservabilityMiddleware()
	if err != nil {
		t.Fatalf("ObservabilityMiddleware: %v", err)
	}
	traceMW, err := trace.CommandMiddleware(rec, "ordering")
	if err != nil {
		t.Fatalf("CommandMiddleware: %v", err)
	}
	bus, err := command.NewBus(
		command.WithMiddleware(
			obsMW,
			traceMW,
		),
	)
	if err != nil {
		t.Fatalf("NewBus: %v", err)
	}
	command.MustRegister(bus, command.Func[placeOrderCmd](func(_ context.Context, _ placeOrderCmd) error {
		return command.Reject(domainErr)
	}))

	dispErr := bus.Dispatch(choreo.WithFlowKey(context.Background(), "rej"), placeOrderCmd{OrderID: "ord-2"})
	if !errors.Is(dispErr, domainErr) || !command.IsRejected(dispErr) {
		t.Fatalf("expected classified rejected error, got %v", dispErr)
	}

	snap, err := rec.Compile()
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	if len(snap.Flows) != 1 || snap.Flows[0].Outcome != choreo.OutcomeRejected {
		t.Fatalf("expected rejected flow outcome, got %+v", snap.Flows)
	}
}

type (
	stubTxProj struct{}
	stubTxB    struct{}
	stubDet    struct{}
	stubDetB   struct{}
	stubReact  struct {
		fn func(context.Context, store.PersistedEvent) error
	}
)

func (*stubTxProj) Name() string                                               { return "tx_proj" }
func (*stubTxProj) Handle(context.Context, pgx.Tx, store.PersistedEvent) error { return nil }
func (*stubTxB) Name() string                                                  { return "tx_batch" }
func (*stubTxB) Handle(context.Context, pgx.Tx, []store.PersistedEvent) error  { return nil }
func (*stubDet) Name() string                                                  { return "det_proj" }
func (*stubDet) Handle(context.Context, store.PersistedEvent) error            { return nil }
func (*stubDetB) Name() string                                                 { return "det_batch" }
func (*stubDetB) Handle(context.Context, []store.PersistedEvent) error         { return nil }
func (r *stubReact) Name() string                                              { return "policy_reactor" }

//nolint:gocritic // interface method signature requires value store.PersistedEvent
func (r *stubReact) React(ctx context.Context, pe store.PersistedEvent) error { return r.fn(ctx, pe) }

func TestConsumerWrappers_PreserveAllFiveHandlerShapesAndCausalChain(t *testing.T) {
	t.Parallel()

	rec, err := choreo.NewRecorder()
	if err != nil {
		t.Fatalf("NewRecorder: %v", err)
	}
	reg := consumer.NewRegistry()

	obsMW, err := command.ObservabilityMiddleware()
	if err != nil {
		t.Fatalf("ObservabilityMiddleware: %v", err)
	}
	traceMW, err := trace.CommandMiddleware(rec, "payments")
	if err != nil {
		t.Fatalf("CommandMiddleware: %v", err)
	}
	bus, err := command.NewBus(
		command.WithMiddleware(
			obsMW,
			traceMW,
		),
	)
	if err != nil {
		t.Fatalf("NewBus: %v", err)
	}
	var sawMissingProductionObs bool
	command.MustRegister(bus, command.Func[placeOrderCmd](func(ctx context.Context, _ placeOrderCmd) error {
		obs, _ := cqrs.ObservabilityFromContext(ctx)
		if obs.CausationID == "" {
			sawMissingProductionObs = true
		}
		return nil
	}))

	pe := store.PersistedEvent{
		StreamType:   "Order",
		StreamID:     "ord-55",
		EventID:      uuid.New(),
		EventType:    "OrderPlaced",
		EventVersion: 1,
		TraceID:      store.NullString{String: uuid.New().String(), Valid: true},
	}

	reactor, err := trace.WrapReactor(rec, "payments", &stubReact{
		fn: func(ctx context.Context, ev store.PersistedEvent) error {
			// Intentionally forget ContextWithEventCausation on first test pass to prove trace
			// never masks missing production causation wiring!
			if err := bus.Dispatch(ctx, placeOrderCmd{OrderID: ev.StreamID}); err != nil {
				return err
			}
			// Now call with real production ContextWithEventCausation.
			causeCtx, cErr := cqrspostgres.ContextWithEventCausation(ctx, ev)
			if cErr != nil {
				return cErr
			}
			return bus.Dispatch(causeCtx, placeOrderCmd{OrderID: ev.StreamID})
		},
	})
	if err != nil {
		t.Fatalf("WrapReactor: %v", err)
	}

	txProj, err := trace.WrapTxProjection(rec, "ordering", &stubTxProj{}, trace.WithReadModel("orders_view"))
	if err != nil {
		t.Fatalf("WrapTxProjection: %v", err)
	}
	txBatch, err := trace.WrapTxBatchProjection(rec, "ordering", &stubTxB{}, trace.WithReadModel("orders_batch_view"), trace.WithOperation("insert"))
	if err != nil {
		t.Fatalf("WrapTxBatchProjection: %v", err)
	}
	detProj, err := trace.WrapDetachedProjection(rec, "ordering", &stubDet{}, trace.WithReadModel("det_orders_view"))
	if err != nil {
		t.Fatalf("WrapDetachedProjection: %v", err)
	}
	detBatch, err := trace.WrapDetachedBatchProjection(rec, "ordering", &stubDetB{}, trace.WithReadModel("det_orders_batch_view"))
	if err != nil {
		t.Fatalf("WrapDetachedBatchProjection: %v", err)
	}
	for _, h := range []any{
		txProj,
		txBatch,
		detProj,
		detBatch,
		reactor,
	} {
		if addErr := reg.Add(h); addErr != nil {
			t.Fatalf("Registry.Add(%T) failed: %v", h, addErr)
		}
	}

	// Ensure consumer options strictly exclusive to Reactor (WithPartialBatchCommit / WithMaxRetries) still accept wrapped reactor!
	reg2 := consumer.NewRegistry()
	if rErr := reg2.Add(reactor, consumer.WithMaxRetries(2), consumer.WithPartialBatchCommit()); rErr != nil {
		t.Fatalf("wrapped Reactor rejected Reactor-only options: %v", rErr)
	}

	rec.BoundedContext("ordering").RecordStep(choreo.WithFlowKey(context.Background(), "consumer-flow"), &choreo.Step{
		StepID:  pe.EventID.String(),
		Kind:    choreo.KindEvent,
		Name:    "OrderPlaced",
		FlowKey: "consumer-flow",
	})
	if reactErr := reactor.React(context.Background(), pe); reactErr != nil {
		t.Fatalf("reactor.React failed: %v", reactErr)
	}
	if !sawMissingProductionObs {
		t.Fatal("choreo/trace must never secretly synthesize cqrs.Observability")
	}

	// Exercise non-ES state persistence helper chain cleanly.
	_, errNil := persistence.NewCommandHandler(persistence.Adapter[struct{}, any]{}, func(placeOrderCmd) string { return "x" }, nil)
	if errNil == nil {
		t.Fatal("expected error")
	}
	emittedCtx, err := trace.RecordEventEmission(context.Background(), rec, "ordering", "OrderUpdated", nil)
	if err != nil {
		t.Fatalf("RecordEventEmission: %v", err)
	}
	trace.RecordProjectionUpdate(emittedCtx, rec, "ordering", trace.ProjectionStep{
		Name:      "OrderReadModel",
		ReadModel: "orders",
		Operation: "update",
	})
}

func TestCommandMiddleware_WithActorExtractorRootOnly(t *testing.T) {
	t.Parallel()

	type actorCtxKey struct{}
	withActor := func(ctx context.Context, role string) context.Context {
		return context.WithValue(ctx, actorCtxKey{}, role)
	}
	actorFrom := func(ctx context.Context) string {
		role, ok := ctx.Value(actorCtxKey{}).(string)
		if !ok {
			return ""
		}
		return role
	}

	type internalCmd struct{ OrderID string }

	rec, err := choreo.NewRecorder()
	if err != nil {
		t.Fatalf("NewRecorder: %v", err)
	}
	rawStore := &fakeEventStore{}
	wrappedStore := trace.WrapEventStore(rec, "ordering", rawStore)

	ordObsMW, err := command.ObservabilityMiddleware()
	if err != nil {
		t.Fatalf("ObservabilityMiddleware ordering: %v", err)
	}
	ordTraceMW, err := trace.CommandMiddleware(rec, "ordering", trace.WithActorExtractor(actorFrom))
	if err != nil {
		t.Fatalf("CommandMiddleware ordering: %v", err)
	}
	orderingBus, err := command.NewBus(
		command.WithMiddleware(
			ordObsMW,
			ordTraceMW,
		),
	)
	if err != nil {
		t.Fatalf("NewBus ordering: %v", err)
	}
	payObsMW, err := command.ObservabilityMiddleware()
	if err != nil {
		t.Fatalf("ObservabilityMiddleware payments: %v", err)
	}
	payTraceMW, err := trace.CommandMiddleware(rec, "payments", trace.WithActorExtractor(actorFrom))
	if err != nil {
		t.Fatalf("CommandMiddleware payments: %v", err)
	}
	paymentsBus, err := command.NewBus(
		command.WithMiddleware(
			payObsMW,
			payTraceMW,
		),
	)
	if err != nil {
		t.Fatalf("NewBus payments: %v", err)
	}

	var reactorDispatched bool
	command.MustRegister(paymentsBus, command.Func[internalCmd](func(_ context.Context, _ internalCmd) error {
		reactorDispatched = true
		return nil
	}))
	reactor, err := trace.WrapReactor(rec, "payments", &stubReact{
		fn: func(ctx context.Context, pe store.PersistedEvent) error {
			// Even if the consumer context still carried an actor value, downstream
			// policy commands have a causal parent step and MUST stay actor-less.
			causeCtx, cErr := cqrspostgres.ContextWithEventCausation(withActor(ctx, "Customer"), pe)
			if cErr != nil {
				return cErr
			}
			return paymentsBus.Dispatch(causeCtx, internalCmd{OrderID: pe.StreamID})
		},
	})
	if err != nil {
		t.Fatalf("WrapReactor: %v", err)
	}

	command.MustRegister(orderingBus, command.Func[placeOrderCmd](func(ctx context.Context, cmd placeOrderCmd) error {
		obs, _ := cqrs.ObservabilityFromContext(ctx)
		res, appendErr := wrappedStore.Append(ctx, nil, store.NoStream(), []store.Event{
			{
				StreamType:   "Order",
				StreamID:     cmd.OrderID,
				EventID:      uuid.New(),
				EventType:    "OrderPlaced",
				EventVersion: 1,
				Payload:      []byte(`{}`),
				TraceID:      store.NullString{String: obs.TraceID, Valid: true},
				CausationID:  store.NullString{String: obs.CommandID, Valid: true},
			},
		})
		if appendErr != nil {
			return appendErr
		}
		return reactor.React(ctx, res.Events[0])
	}))

	rootCtx := withActor(choreo.WithFlowKey(context.Background(), "actor-root"), " Customer ")
	if dispErr := orderingBus.Dispatch(rootCtx, placeOrderCmd{OrderID: "ord-99"}); dispErr != nil {
		t.Fatalf("Dispatch: %v", dispErr)
	}
	if !reactorDispatched {
		t.Fatal("expected downstream internal command to execute")
	}

	snap, err := rec.Compile()
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	var foundRoot, foundChild bool
	for _, n := range snap.Nodes {
		if n.Name == "placeOrderCmd" {
			foundRoot = true
			if n.Actor != "Customer" || n.ParentID != "" {
				t.Fatalf("root command node = %+v, want Actor=Customer ParentID=\"\"", n)
			}
		}
		if n.Name == "internalCmd" {
			foundChild = true
			if n.Actor != "" || n.ParentID == "" {
				t.Fatalf("downstream policy command MUST remain actor-less with active causal parent, got %+v", n)
			}
		}
	}
	if !foundRoot || !foundChild {
		t.Fatalf("missing expected nodes: root=%v child=%v", foundRoot, foundChild)
	}
	if len(snap.Flows) != 1 || snap.Flows[0].Actor != "Customer" {
		t.Fatalf("expected Flow.Actor=Customer, got %+v", snap.Flows)
	}
}

func TestCommandMiddleware_StrictCausalResolutionAndActorGuard(t *testing.T) {
	t.Parallel()

	t.Run("WithFlowKey context resolves registered obs.CausationID and trims fields", func(t *testing.T) {
		t.Parallel()

		rec, err := choreo.NewRecorder()
		if err != nil {
			t.Fatalf("NewRecorder: %v", err)
		}
		evID := uuid.New().String()
		rec.BindTraceState("evt:"+evID, choreo.TraceState{
			TraceID:       "cached-trace",
			CurrentStepID: "step-ev-1",
			FlowKey:       "ev-flow",
		})

		actorCalled := false
		traceMW, err := trace.CommandMiddleware(rec, "ordering", trace.WithActorExtractor(func(context.Context) string {
			actorCalled = true
			return "Customer"
		}))
		if err != nil {
			t.Fatalf("CommandMiddleware: %v", err)
		}
		bus, err := command.NewBus(
			command.WithMiddleware(
				traceMW,
			),
		)
		if err != nil {
			t.Fatalf("NewBus: %v", err)
		}
		command.MustRegister(bus, command.Func[placeOrderCmd](func(context.Context, placeOrderCmd) error {
			return nil
		}))

		ctx := choreo.WithFlowKey(context.Background(), "caller-flow")
		ctx = cqrs.WithObservability(ctx, cqrs.Observability{
			TraceID:     "  obs-trace-1  ",
			CommandID:   "cmd-1",
			CausationID: "  " + evID + "  ",
		})
		if err := bus.Dispatch(ctx, placeOrderCmd{OrderID: "ord-1"}); err != nil {
			t.Fatalf("Dispatch: %v", err)
		}
		if actorCalled {
			t.Fatal("actorExtractor must not be called when obs.CausationID is present")
		}

		nodes := rec.RawNodes()
		if len(nodes) != 1 {
			t.Fatalf("got %d raw nodes, want 1", len(nodes))
		}
		n := nodes[0]
		if n.ParentID != "step-ev-1" || n.TraceID != "obs-trace-1" || n.FlowKey != "caller-flow" || n.Actor != "" {
			t.Fatalf("unexpected node: %+v", n)
		}
	})

	t.Run("unregistered obs.CausationID does not set raw ParentID and skips actorExtractor", func(t *testing.T) {
		t.Parallel()

		rec, err := choreo.NewRecorder()
		if err != nil {
			t.Fatalf("NewRecorder: %v", err)
		}
		actorCalled := false
		traceMW, err := trace.CommandMiddleware(rec, "ordering", trace.WithActorExtractor(func(context.Context) string {
			actorCalled = true
			return "Customer"
		}))
		if err != nil {
			t.Fatalf("CommandMiddleware: %v", err)
		}
		bus, err := command.NewBus(
			command.WithMiddleware(
				traceMW,
			),
		)
		if err != nil {
			t.Fatalf("NewBus: %v", err)
		}
		command.MustRegister(bus, command.Func[placeOrderCmd](func(context.Context, placeOrderCmd) error {
			return nil
		}))

		ctx := cqrs.WithObservability(context.Background(), cqrs.Observability{
			TraceID:     "obs-trace-2",
			CommandID:   "cmd-2",
			CausationID: "unregistered-cause",
		})
		if err := bus.Dispatch(ctx, placeOrderCmd{OrderID: "ord-2"}); err != nil {
			t.Fatalf("Dispatch: %v", err)
		}
		if actorCalled {
			t.Fatal("actorExtractor must not be called for untraced downstream command with obs.CausationID")
		}

		nodes := rec.RawNodes()
		if len(nodes) != 1 {
			t.Fatalf("got %d raw nodes, want 1", len(nodes))
		}
		if nodes[0].ParentID != "" || nodes[0].Actor != "" || nodes[0].TraceID != "obs-trace-2" {
			t.Fatalf("unexpected node: %+v", nodes[0])
		}
	})

	t.Run("missing obs.TraceID is not rescued from cached cmdKey TraceID", func(t *testing.T) {
		t.Parallel()

		rec, err := choreo.NewRecorder()
		if err != nil {
			t.Fatalf("NewRecorder: %v", err)
		}
		parentCmdID := "parent-cmd-1"
		rec.BindTraceState("cmd:"+parentCmdID, choreo.TraceState{
			TraceID:       "cached-parent-trace",
			CurrentStepID: "step-parent-cmd",
			FlowKey:       "parent-flow",
		})

		var insideState choreo.TraceState
		traceMW, err := trace.CommandMiddleware(rec, "ordering")
		if err != nil {
			t.Fatalf("CommandMiddleware: %v", err)
		}
		bus, err := command.NewBus(
			command.WithMiddleware(
				traceMW,
			),
		)
		if err != nil {
			t.Fatalf("NewBus: %v", err)
		}
		command.MustRegister(bus, command.Func[placeOrderCmd](func(ctx context.Context, _ placeOrderCmd) error {
			insideState, _ = choreo.TraceStateFromContext(ctx)
			return nil
		}))

		ctx := cqrs.WithObservability(context.Background(), cqrs.Observability{
			CommandID:   "child-cmd-1",
			CausationID: parentCmdID,
		})
		if err := bus.Dispatch(ctx, placeOrderCmd{OrderID: "ord-3"}); err != nil {
			t.Fatalf("Dispatch: %v", err)
		}
		// Without obs.TraceID, middleware passes the original context (without cached TraceID) to the handler.
		if insideState.TraceID == "cached-parent-trace" {
			t.Fatalf("handler received rescued cached TraceID: %+v", insideState)
		}

		nodes := rec.RawNodes()
		if len(nodes) != 1 {
			t.Fatalf("got %d raw nodes, want 1", len(nodes))
		}
		n := nodes[0]
		if n.ParentID != "step-parent-cmd" || n.FlowKey != "parent-flow" || n.TraceID == "cached-parent-trace" {
			t.Fatalf("unexpected node: %+v", n)
		}
	})
}

func TestCommandMiddleware_PreservesFirstCmdKeyBindingOnDuplicateCommandID(t *testing.T) {
	t.Parallel()

	rec, err := choreo.NewRecorder()
	if err != nil {
		t.Fatalf("NewRecorder: %v", err)
	}
	traceMW, err := trace.CommandMiddleware(rec, "ordering")
	if err != nil {
		t.Fatalf("CommandMiddleware: %v", err)
	}
	bus, err := command.NewBus(
		command.WithMiddleware(
			traceMW,
		),
	)
	if err != nil {
		t.Fatalf("NewBus: %v", err)
	}
	command.MustRegister(bus, command.Func[placeOrderCmd](func(context.Context, placeOrderCmd) error {
		return nil
	}))

	sharedCmdID := uuid.New().String()
	firstCtx := choreo.WithFlowKey(context.Background(), "flow-first")
	firstCtx = cqrs.WithObservability(firstCtx, cqrs.Observability{
		CommandID: sharedCmdID,
		TraceID:   "trace-first",
	})
	secondCtx := choreo.WithFlowKey(context.Background(), "flow-second")
	secondCtx = cqrs.WithObservability(secondCtx, cqrs.Observability{
		CommandID: sharedCmdID,
		TraceID:   "trace-second",
	})

	if err := bus.Dispatch(firstCtx, placeOrderCmd{OrderID: "ord-dup"}); err != nil {
		t.Fatalf("first Dispatch: %v", err)
	}
	if err := bus.Dispatch(secondCtx, placeOrderCmd{OrderID: "ord-dup"}); err != nil {
		t.Fatalf("second Dispatch: %v", err)
	}

	nodes := rec.RawNodes()
	if len(nodes) != 2 {
		t.Fatalf("got %d raw nodes, want 2", len(nodes))
	}
	firstStepID := nodes[0].ID
	if nodes[1].ID == firstStepID {
		t.Fatalf("expected distinct step IDs on duplicate dispatch, both %q", firstStepID)
	}

	corr, ok := rec.LookupCorrelation("cmd:" + sharedCmdID)
	if !ok || corr != firstStepID {
		t.Fatalf("cmdKey correlation = (%q, %v), want first step %q", corr, ok, firstStepID)
	}
	st, ok := rec.LookupTraceState("cmd:" + sharedCmdID)
	wantState := choreo.TraceState{
		TraceID:       "trace-first",
		CurrentStepID: firstStepID,
		FlowKey:       "flow-first",
	}
	if !ok || st != wantState {
		t.Fatalf("cmdKey trace state = (%+v, %v), want (%+v, true)", st, ok, wantState)
	}
}

type namedStubReactor struct {
	name string
	fn   func(context.Context, store.PersistedEvent) error
}

func (r *namedStubReactor) Name() string { return r.name }

//nolint:gocritic // interface method signature requires value store.PersistedEvent
func (r *namedStubReactor) React(ctx context.Context, pe store.PersistedEvent) error {
	if r.fn != nil {
		return r.fn(ctx, pe)
	}
	return nil
}

func TestWrapReactorAndProjections_DistinguishRolesAndDelivery(t *testing.T) {
	t.Parallel()

	rec, err := choreo.NewRecorder()
	if err != nil {
		t.Fatalf("NewRecorder: %v", err)
	}
	ev := store.PersistedEvent{
		StreamType:     "Order",
		StreamID:       "ord-1",
		EventID:        uuid.New(),
		EventType:      "OrderPlaced",
		EventVersion:   1,
		GlobalPosition: 1,
		TransactionID:  1,
	}

	rootCtx := choreo.WithFlowKey(context.Background(), "roles")
	rec.BoundedContext("ordering").RecordStep(rootCtx, &choreo.Step{
		StepID:  ev.EventID.String(),
		Kind:    choreo.KindEvent,
		Name:    "OrderPlaced",
		FlowKey: "roles",
	})

	asyncProj, err := trace.WrapTxProjection(rec, "ordering", &stubTxProj{}, trace.WithReadModel("ordering.orders"))
	if err != nil {
		t.Fatalf("WrapTxProjection asyncProj: %v", err)
	}
	if err := asyncProj.Handle(context.Background(), nil, ev); err != nil {
		t.Fatalf("asyncProj.Handle: %v", err)
	}

	namedProj, err := trace.WrapTxProjection(
		rec,
		"ordering",
		&stubTxProj{},
		trace.WithProjectionName("order_board"),
		trace.WithReadModel("ordering.order_board"),
	)
	if err != nil {
		t.Fatalf("WrapTxProjection namedProj: %v", err)
	}
	if err := namedProj.Handle(context.Background(), nil, ev); err != nil {
		t.Fatalf("namedProj.Handle: %v", err)
	}

	inlineProj, err := trace.WrapInlineProjection(rec, "ordering", "ordering.inline_orders", &fakeInlineProj{})
	if err != nil {
		t.Fatalf("WrapInlineProjection: %v", err)
	}
	if err := inlineProj.Handle(context.Background(), nil, ev); err != nil {
		t.Fatalf("inlineProj.Handle: %v", err)
	}

	defaultReactor, err := trace.WrapReactor(rec, "ordering", &namedStubReactor{name: "EmailPolicy"})
	if err != nil {
		t.Fatalf("WrapReactor default: %v", err)
	}
	if err := defaultReactor.React(context.Background(), ev); err != nil {
		t.Fatalf("defaultReactor.React: %v", err)
	}

	namedReactor, err := trace.WrapReactor(
		rec,
		"ordering",
		&namedStubReactor{name: "internal_webhook_handler"},
		trace.WithPolicyName("WebhookPolicy"),
	)
	if err != nil {
		t.Fatalf("WrapReactor named: %v", err)
	}
	if err := namedReactor.React(context.Background(), ev); err != nil {
		t.Fatalf("namedReactor.React: %v", err)
	}

	var relaySawParent bool
	relayReactor, err := trace.WrapReactor(rec, "ordering", &namedStubReactor{
		name: "RelayBridge",
		fn: func(ctx context.Context, _ store.PersistedEvent) error {
			st, ok := choreo.TraceStateFromContext(ctx)
			relaySawParent = ok && st.CurrentStepID == ev.EventID.String()
			return nil
		},
	}, trace.WithReactorAsRelay())
	if err != nil {
		t.Fatalf("WrapReactor relay: %v", err)
	}
	if err := relayReactor.React(context.Background(), ev); err != nil {
		t.Fatalf("relayReactor.React: %v", err)
	}
	if !relaySawParent {
		t.Fatal("WithReactorAsRelay must preserve event step as causal parent")
	}

	snap, err := rec.Compile()
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}

	byName := make(map[string]choreo.Node, len(snap.Nodes))
	for _, n := range snap.Nodes {
		byName[n.Name] = n
	}

	if got := byName["tx_proj"]; got.Kind != choreo.KindProjection || got.Delivery != choreo.DeliveryAsync {
		t.Fatalf("tx_proj = %+v, want projection with delivery=async", got)
	}
	if got := byName["order_board"]; got.Kind != choreo.KindProjection || got.Delivery != choreo.DeliveryAsync || got.ReadModel != "ordering.order_board" {
		t.Fatalf("order_board = %+v, want overridden projection name and read model", got)
	}
	if got := byName["order_summary"]; got.Kind != choreo.KindProjection || got.Delivery != choreo.DeliveryInline {
		t.Fatalf("order_summary = %+v, want projection with delivery=inline", got)
	}
	if got := byName["EmailPolicy"]; got.Kind != choreo.KindPolicy {
		t.Fatalf("EmailPolicy = %+v, want KindPolicy", got)
	}
	if got := byName["WebhookPolicy"]; got.Kind != choreo.KindPolicy {
		t.Fatalf("WebhookPolicy = %+v, want KindPolicy", got)
	}
	if _, exists := byName["internal_webhook_handler"]; exists {
		t.Fatalf("WithPolicyName override should supersede handler name, got %+v", byName["internal_webhook_handler"])
	}
	if _, exists := byName["RelayBridge"]; exists {
		t.Fatalf("RelayBridge with WithReactorAsRelay must not emit a node, got %+v", byName["RelayBridge"])
	}
}

func TestRoutedCommandMiddleware(t *testing.T) {
	t.Parallel()

	type capturePaymentCmd struct{ ID string }

	rec, err := choreo.NewRecorder()
	if err != nil {
		t.Fatalf("NewRecorder: %v", err)
	}
	obsMW, err := command.ObservabilityMiddleware()
	if err != nil {
		t.Fatalf("ObservabilityMiddleware: %v", err)
	}
	routedMW, err := trace.RoutedCommandMiddleware(rec, func(cmd any) string {
		switch cmd.(type) {
		case placeOrderCmd:
			return "ordering"
		case capturePaymentCmd:
			return "payments"
		default:
			return ""
		}
	})
	if err != nil {
		t.Fatalf("RoutedCommandMiddleware: %v", err)
	}
	bus, err := command.NewBus(
		command.WithMiddleware(
			obsMW,
			routedMW,
		),
	)
	if err != nil {
		t.Fatalf("NewBus: %v", err)
	}

	command.MustRegister(bus, command.Func[placeOrderCmd](func(context.Context, placeOrderCmd) error {
		return nil
	}))
	command.MustRegister(bus, command.Func[capturePaymentCmd](func(context.Context, capturePaymentCmd) error {
		return nil
	}))

	if dErr := bus.Dispatch(choreo.WithFlowKey(context.Background(), "order"), placeOrderCmd{OrderID: "o1"}); dErr != nil {
		t.Fatalf("Dispatch ordering: %v", dErr)
	}
	if dErr := bus.Dispatch(choreo.WithFlowKey(context.Background(), "pay"), capturePaymentCmd{ID: "p1"}); dErr != nil {
		t.Fatalf("Dispatch payments: %v", dErr)
	}

	snap, err := rec.Compile()
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	byName := make(map[string]choreo.Node, len(snap.Nodes))
	for _, n := range snap.Nodes {
		byName[n.Name] = n
	}
	if byName["placeOrderCmd"].BC != "ordering" {
		t.Fatalf("placeOrderCmd BC = %q, want ordering", byName["placeOrderCmd"].BC)
	}
	if byName["capturePaymentCmd"].BC != "payments" {
		t.Fatalf("capturePaymentCmd BC = %q, want payments", byName["capturePaymentCmd"].BC)
	}
}

func TestWrapInlineProjection_OptionOverrides(t *testing.T) {
	t.Parallel()

	rec, err := choreo.NewRecorder()
	if err != nil {
		t.Fatalf("NewRecorder: %v", err)
	}
	ev := store.PersistedEvent{
		EventID:       uuid.New(),
		StreamType:    "expense",
		StreamID:      "exp-1",
		StreamVersion: 1,
		EventType:     "ExpenseSubmitted",
	}
	ctx := choreo.WithTraceState(context.Background(), choreo.TraceState{
		TraceID: "tr-inline",
		FlowKey: "inline-opts",
	})
	rec.BoundedContext("expense").RecordStep(ctx, &choreo.Step{
		StepID: ev.EventID.String(),
		Kind:   choreo.KindEvent,
		Name:   ev.EventType,
	})

	// Named override replaces inner.Name() without breaking default 4-arg callers.
	p, err := trace.WrapInlineProjection(
		rec,
		"expense",
		"expense.expense_claims",
		&fakeInlineProj{},
		trace.WithProjectionName("expense_claims"),
		trace.WithOperation("update"),
	)
	if err != nil {
		t.Fatalf("WrapInlineProjection: %v", err)
	}
	if err := p.Handle(ctx, nil, ev); err != nil {
		t.Fatalf("WrapInlineProjection.Handle: %v", err)
	}

	bp, err := trace.WrapInlineBatchProjection(
		rec,
		"expense",
		"expense.expense_claims_batch",
		&fakeInlineBatchProj{},
		trace.WithProjectionName("expense_claims_batch"),
		trace.WithReadModel("expense.claims_read"),
		trace.WithOperation("upsert"),
	)
	if err != nil {
		t.Fatalf("WrapInlineBatchProjection: %v", err)
	}
	if err := bp.Handle(ctx, nil, []store.PersistedEvent{ev}); err != nil {
		t.Fatalf("WrapInlineBatchProjection.Handle: %v", err)
	}

	snap, err := rec.Compile()
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	byName := make(map[string]choreo.Node, len(snap.Nodes))
	for _, n := range snap.Nodes {
		byName[n.Name] = n
	}
	if got := byName["expense_claims"]; got.Kind != choreo.KindProjection || got.Operation != "update" || got.ReadModel != "expense.expense_claims" {
		t.Fatalf("expense_claims node = %+v", got)
	}
	if got := byName["expense_claims_batch"]; got.Kind != choreo.KindProjection || got.ReadModel != "expense.claims_read" || got.Operation != "upsert" {
		t.Fatalf("expense_claims_batch node = %+v", got)
	}
}

func TestWrapInlineProjection_DefaultsAndEdgeCases(t *testing.T) {
	t.Parallel()

	rec, err := choreo.NewRecorder()
	if err != nil {
		t.Fatalf("NewRecorder: %v", err)
	}
	ev := store.PersistedEvent{
		EventID:       uuid.New(),
		StreamType:    "expense",
		StreamID:      "exp-2",
		StreamVersion: 1,
		EventType:     "ExpenseSubmitted",
	}
	ctx := choreo.WithTraceState(context.Background(), choreo.TraceState{
		TraceID: "tr-inline-edge",
		FlowKey: "inline-edges",
	})
	rec.BoundedContext("expense").RecordStep(ctx, &choreo.Step{
		StepID: ev.EventID.String(),
		Kind:   choreo.KindEvent,
		Name:   ev.EventType,
	})

	// Nil recorder returns valid inner unchanged; nil inner returns an error.
	inner := &fakeInlineProj{}
	innerBatch := &fakeInlineBatchProj{}
	if got, wrapErr := trace.WrapInlineProjection(nil, "expense", "m", inner, trace.WithProjectionName("x")); wrapErr != nil || got != inner {
		t.Fatalf("WrapInlineProjection(nil rec) = (%v, %v), want (inner, nil)", got, wrapErr)
	}
	if got, wrapErr := trace.WrapInlineProjection(rec, "expense", "m", nil, trace.WithProjectionName("x")); wrapErr == nil || got != nil {
		t.Fatalf("WrapInlineProjection(nil inner) = (%v, %v), want (nil, error)", got, wrapErr)
	}
	if got, wrapErr := trace.WrapInlineBatchProjection(nil, "expense", "m", innerBatch, trace.WithProjectionName("x")); wrapErr != nil || got != innerBatch {
		t.Fatalf("WrapInlineBatchProjection(nil rec) = (%v, %v), want (innerBatch, nil)", got, wrapErr)
	}
	if got, wrapErr := trace.WrapInlineBatchProjection(rec, "expense", "m", nil, trace.WithProjectionName("x")); wrapErr == nil || got != nil {
		t.Fatalf("WrapInlineBatchProjection(nil inner) = (%v, %v), want (nil, error)", got, wrapErr)
	}

	// Blank readModel, blank op, nil option, and unnamed inner without WithProjectionName fail loudly.
	if _, wrapErr := trace.WrapInlineBatchProjection(rec, "expense", "   ", innerBatch); wrapErr == nil {
		t.Fatal("expected error for blank readModel without WithReadModel")
	}
	if _, wrapErr := trace.WrapInlineProjection(rec, "expense", "ignored.model", inner, nil, trace.WithReadModel("expense.custom_model")); wrapErr == nil {
		t.Fatal("expected error for nil ConsumerOption")
	}
	if _, wrapErr := trace.WrapInlineProjection(rec, "expense", "expense.m", inner, trace.WithOperation("   ")); wrapErr == nil {
		t.Fatal("expected error for blank WithOperation")
	}
	if _, wrapErr := trace.WrapInlineProjection(rec, "expense", "expense.m", &unnamedInlineProj{}); wrapErr == nil {
		t.Fatal("expected error for unnamed inline projection without WithProjectionName")
	}
	if _, wrapErr := trace.WrapInlineBatchProjection(rec, "expense", "expense.m", &unnamedInlineBatchProj{}); wrapErr == nil {
		t.Fatal("expected error for unnamed inline batch projection without WithProjectionName")
	}

	// WithReadModel alone preserves inner.Name() while overriding ReadModel and keeping default upsert operation.
	pModelOnly, err := trace.WrapInlineProjection(
		rec,
		"expense",
		"ignored.model",
		inner,
		trace.WithReadModel("expense.custom_model"),
	)
	if err != nil {
		t.Fatalf("pModelOnly: %v", err)
	}
	if err := pModelOnly.Handle(ctx, nil, ev); err != nil {
		t.Fatalf("pModelOnly.Handle: %v", err)
	}

	// Empty batch invokes inner and emits no extra projection node.
	emptyCalled := 0
	bpEmpty, err := trace.WrapInlineBatchProjection(rec, "expense", "empty_model", &unnamedInlineBatchProj{
		fn: func() error { emptyCalled++; return nil },
	}, trace.WithProjectionName("never_recorded"))
	if err != nil {
		t.Fatalf("bpEmpty: %v", err)
	}
	if err := bpEmpty.Handle(ctx, nil, nil); err != nil {
		t.Fatalf("bpEmpty.Handle: %v", err)
	}
	if emptyCalled != 1 {
		t.Fatalf("empty batch inner called %d times, want 1", emptyCalled)
	}

	// Inner error propagation records rejected outcome and error text.
	wantErr := errors.New("db write failed")
	pErr, err := trace.WrapInlineProjection(rec, "expense", "err_model", &unnamedInlineProj{err: wantErr}, trace.WithProjectionName("err_inline"))
	if err != nil {
		t.Fatalf("pErr: %v", err)
	}
	if err := pErr.Handle(ctx, nil, ev); !errors.Is(err, wantErr) {
		t.Fatalf("pErr.Handle err = %v, want %v", err, wantErr)
	}
	bpErr, err := trace.WrapInlineBatchProjection(rec, "expense", "err_batch_model", &unnamedInlineBatchProj{
		fn: func() error { return wantErr },
	}, trace.WithProjectionName("err_batch"))
	if err != nil {
		t.Fatalf("bpErr: %v", err)
	}
	if err := bpErr.Handle(ctx, nil, []store.PersistedEvent{ev}); !errors.Is(err, wantErr) {
		t.Fatalf("bpErr.Handle err = %v, want %v", err, wantErr)
	}

	snap, err := rec.Compile()
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	byName := make(map[string]choreo.Node, len(snap.Nodes))
	for _, n := range snap.Nodes {
		byName[n.Name] = n
	}

	if got := byName[inner.Name()]; got.ReadModel != "expense.custom_model" || got.Operation != "upsert" {
		t.Fatalf("pModelOnly node = %+v", got)
	}
	if _, exists := byName["never_recorded"]; exists {
		t.Fatalf("empty batch should not emit projection node, got %+v", byName["never_recorded"])
	}
	if got := byName["err_inline"]; got.Outcome != choreo.OutcomeRejected || got.Error != wantErr.Error() {
		t.Fatalf("err_inline node = %+v, want rejected with %q", got, wantErr.Error())
	}
	if got := byName["err_batch"]; got.Outcome != choreo.OutcomeRejected || got.Error != wantErr.Error() {
		t.Fatalf("err_batch node = %+v, want rejected with %q", got, wantErr.Error())
	}
}

func TestWrapInlineProjection_PreservesReadModelVerbatim(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name          string
		bc            string
		readModel     string
		batch         bool
		opts          []trace.ConsumerOption
		wantNodeName  string
		wantReadModel string
	}{
		{
			name:          "bare readModel preserved verbatim",
			bc:            "ordering",
			readModel:     "order_summaries",
			wantNodeName:  "order_summary",
			wantReadModel: "order_summaries",
		},
		{
			name:          "trimmed bare readModel preserved verbatim",
			bc:            "ordering",
			readModel:     "  order_summaries  ",
			wantNodeName:  "order_summary",
			wantReadModel: "order_summaries",
		},
		{
			name:          "qualified with bc preserved verbatim",
			bc:            "ordering",
			readModel:     "ordering.order_summaries",
			wantNodeName:  "order_summary",
			wantReadModel: "ordering.order_summaries",
		},
		{
			name:          "qualified with custom schema preserved verbatim",
			bc:            "ordering",
			readModel:     "custom_schema.order_summaries",
			wantNodeName:  "order_summary",
			wantReadModel: "custom_schema.order_summaries",
		},
		{
			name:          "WithReadModel bare override preserved verbatim",
			bc:            "ordering",
			readModel:     "ignored.table",
			opts:          []trace.ConsumerOption{trace.WithReadModel("order_summaries")},
			wantNodeName:  "order_summary",
			wantReadModel: "order_summaries",
		},
		{
			name:          "empty readModel with WithProjectionName returns error",
			bc:            "ordering",
			readModel:     "",
			opts:          []trace.ConsumerOption{trace.WithProjectionName("order_summaries")},
			wantNodeName:  "",
			wantReadModel: "",
		},
		{
			name:          "empty bc leaves bare readModel verbatim",
			bc:            "",
			readModel:     "order_summaries",
			wantNodeName:  "order_summary",
			wantReadModel: "order_summaries",
		},
		{
			name:          "whitespace bc leaves bare readModel verbatim",
			bc:            "   ",
			readModel:     "order_summaries",
			wantNodeName:  "order_summary",
			wantReadModel: "order_summaries",
		},
		{
			name:          "batch projection bare readModel preserved verbatim",
			bc:            "ordering",
			readModel:     "order_summaries_batch",
			batch:         true,
			wantNodeName:  "expense.expense_claims_batch.v1",
			wantReadModel: "order_summaries_batch",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			rec, err := choreo.NewRecorder()
			if err != nil {
				t.Fatalf("NewRecorder: %v", err)
			}
			ev := store.PersistedEvent{
				EventID:       uuid.New(),
				StreamType:    "Order",
				StreamID:      "ord-norm",
				StreamVersion: 1,
				EventType:     "OrderPlaced",
			}
			ctx := choreo.WithTraceState(context.Background(), choreo.TraceState{
				TraceID: "tr-norm",
				FlowKey: "norm-flow",
			})
			rec.BoundedContext(tc.bc).RecordStep(ctx, &choreo.Step{
				StepID: ev.EventID.String(),
				Kind:   choreo.KindEvent,
				Name:   ev.EventType,
			})

			if tc.batch {
				bp, wrapErr := trace.WrapInlineBatchProjection(rec, tc.bc, tc.readModel, &fakeInlineBatchProj{}, tc.opts...)
				if tc.wantReadModel == "" {
					if wrapErr == nil {
						t.Fatal("expected error for empty readModel")
					}
					return
				}
				if wrapErr != nil {
					t.Fatalf("WrapInlineBatchProjection: %v", wrapErr)
				}
				if err := bp.Handle(ctx, nil, []store.PersistedEvent{ev}); err != nil {
					t.Fatalf("Handle batch: %v", err)
				}
			} else {
				p, wrapErr := trace.WrapInlineProjection(rec, tc.bc, tc.readModel, &fakeInlineProj{}, tc.opts...)
				if tc.wantReadModel == "" {
					if wrapErr == nil {
						t.Fatal("expected error for empty readModel")
					}
					return
				}
				if wrapErr != nil {
					t.Fatalf("WrapInlineProjection: %v", wrapErr)
				}
				if err := p.Handle(ctx, nil, ev); err != nil {
					t.Fatalf("Handle: %v", err)
				}
			}

			snap, err := rec.Compile()
			if err != nil {
				t.Fatalf("Compile: %v", err)
			}
			var got *choreo.Node
			for i := range snap.Nodes {
				if snap.Nodes[i].Kind == choreo.KindProjection {
					got = &snap.Nodes[i]
					break
				}
			}
			if got == nil || len(snap.Nodes) != 2 {
				t.Fatalf("got %d nodes, want event + projection: %+v", len(snap.Nodes), snap.Nodes)
			}
			if got.Name != tc.wantNodeName || got.ReadModel != tc.wantReadModel {
				t.Fatalf("node Name=%q ReadModel=%q, want Name=%q ReadModel=%q",
					got.Name, got.ReadModel, tc.wantNodeName, tc.wantReadModel)
			}
		})
	}
}

type fakeInlineBatchProj struct{}

func (*fakeInlineBatchProj) Name() string { return "expense.expense_claims_batch.v1" }
func (*fakeInlineBatchProj) Handle(context.Context, pgx.Tx, []store.PersistedEvent) error {
	return nil
}

type unnamedInlineProj struct {
	err error
}

func (*unnamedInlineProj) Name() string { return "   " }
func (p *unnamedInlineProj) Handle(context.Context, pgx.Tx, store.PersistedEvent) error {
	return p.err
}

type unnamedInlineBatchProj struct {
	fn func() error
}

func (*unnamedInlineBatchProj) Name() string { return "" }
func (p *unnamedInlineBatchProj) Handle(context.Context, pgx.Tx, []store.PersistedEvent) error {
	if p.fn != nil {
		return p.fn()
	}
	return nil
}

func TestRecordEventEmission_OptionsAndEdgeCases(t *testing.T) {
	t.Parallel()

	t.Run("default generates UUID and binds evtKey", func(t *testing.T) {
		t.Parallel()

		rec, err := choreo.NewRecorder()
		if err != nil {
			t.Fatalf("NewRecorder: %v", err)
		}
		parentCtx := choreo.WithTraceState(context.Background(), choreo.TraceState{
			TraceID:       "tr-evt-default",
			CurrentStepID: "cmd-1",
			FlowKey:       "happy",
		})
		meta := map[string]any{"source": "state"}
		childCtx, err := trace.RecordEventEmission(parentCtx, rec, "ordering", "OrderPlaced", meta)
		if err != nil {
			t.Fatalf("RecordEventEmission: %v", err)
		}
		meta["source"] = "mutated"

		st, ok := choreo.TraceStateFromContext(childCtx)
		if !ok {
			t.Fatal("expected TraceState on childCtx")
		}
		if st.CurrentStepID == "" {
			t.Fatal("expected generated CurrentStepID")
		}
		if _, err := uuid.Parse(st.CurrentStepID); err != nil {
			t.Fatalf("expected valid UUID step ID, got %q: %v", st.CurrentStepID, err)
		}
		if st.TraceID != "tr-evt-default" || st.FlowKey != "happy" {
			t.Fatalf("unexpected child TraceState: %+v", st)
		}

		bound, found := rec.LookupTraceState("evt:" + st.CurrentStepID)
		if !found || bound != st {
			t.Fatalf("LookupTraceState = (%+v, %v), want (%+v, true)", bound, found, st)
		}

		raw := rec.RawNodes()
		if len(raw) != 1 {
			t.Fatalf("got %d raw nodes, want 1: %+v", len(raw), raw)
		}
		n := raw[0]
		if n.ID != st.CurrentStepID || n.ParentID != "cmd-1" || n.TraceID != "tr-evt-default" || n.FlowKey != "happy" {
			t.Fatalf("unexpected raw node: %+v", n)
		}
		if n.Kind != choreo.KindEvent || n.Name != "OrderPlaced" || n.BC != "ordering" {
			t.Fatalf("unexpected raw node metadata fields: %+v", n)
		}
		if got := n.Metadata["source"]; got != "state" {
			t.Fatalf("metadata mutated after emission: got %v, want state", got)
		}
	})

	t.Run("WithEventStepID preserves trimmed ID and binds evtKey", func(t *testing.T) {
		t.Parallel()

		rec, err := choreo.NewRecorder()
		if err != nil {
			t.Fatalf("NewRecorder: %v", err)
		}
		parentCtx := choreo.WithTraceState(context.Background(), choreo.TraceState{
			TraceID:       "tr-evt-custom",
			CurrentStepID: "cmd-custom",
			FlowKey:       "custom-flow",
		})
		childCtx, err := trace.RecordEventEmission(
			parentCtx,
			rec,
			"ordering",
			"OrderPaid",
			map[string]any{"amount": 42},
			trace.WithEventStepID("  evt-custom-1  "),
		)
		if err != nil {
			t.Fatalf("RecordEventEmission: %v", err)
		}
		st, ok := choreo.TraceStateFromContext(childCtx)
		if !ok || st.CurrentStepID != "evt-custom-1" {
			t.Fatalf("child TraceState = (%+v, %v), want CurrentStepID=evt-custom-1", st, ok)
		}
		bound, found := rec.LookupTraceState("evt:evt-custom-1")
		if !found || bound != st {
			t.Fatalf("LookupTraceState = (%+v, %v), want (%+v, true)", bound, found, st)
		}
		raw := rec.RawNodes()
		if len(raw) != 1 || raw[0].ID != "evt-custom-1" || raw[0].ParentID != "cmd-custom" {
			t.Fatalf("unexpected raw nodes: %+v", raw)
		}
	})

	t.Run("blank WithEventStepID and nil option return errors without recording", func(t *testing.T) {
		t.Parallel()

		rec, err := choreo.NewRecorder()
		if err != nil {
			t.Fatalf("NewRecorder: %v", err)
		}
		if _, err := trace.RecordEventEmission(context.Background(), rec, "ordering", "OrderDrafted", nil, nil); err == nil {
			t.Fatal("expected error for nil EventEmissionOption")
		}
		if _, err := trace.RecordEventEmission(context.Background(), rec, "ordering", "OrderDrafted", nil, trace.WithEventStepID("   ")); err == nil {
			t.Fatal("expected error for blank WithEventStepID")
		}
		if _, err := trace.RecordEventEmission(context.Background(), rec, "ordering", "OrderKept", nil, trace.WithEventStepID("evt-kept"), trace.WithEventStepID("   ")); err == nil {
			t.Fatal("expected error for trailing blank WithEventStepID")
		}
		if _, err := trace.RecordEventEmission(context.Background(), nil, "ordering", "OrderKept", nil, trace.WithEventStepID("   ")); err == nil {
			t.Fatal("expected error for blank WithEventStepID even with nil recorder")
		}
		if _, err := trace.RecordEventEmission(context.Background(), nil, "ordering", "OrderKept", nil, nil); err == nil {
			t.Fatal("expected error for nil option even with nil recorder")
		}
		if got := rec.RawNodes(); len(got) != 0 {
			t.Fatalf("expected 0 recorded nodes after rejected options, got %+v", got)
		}
	})

	t.Run("nil recorder with valid options returns ctx unchanged without error", func(t *testing.T) {
		t.Parallel()

		type markerKey struct{}
		ctx := context.WithValue(context.Background(), markerKey{}, "present")
		got, err := trace.RecordEventEmission(ctx, nil, "ordering", "OrderSkipped", map[string]any{"k": "v"}, trace.WithEventStepID("evt-x"))
		if err != nil || got != ctx {
			t.Fatalf("RecordEventEmission(nil rec) = (%v, %v), want (ctx, nil)", got, err)
		}
		var nilCtx context.Context
		if gotNil, err := trace.RecordEventEmission(nilCtx, nil, "ordering", "OrderSkipped", nil); err != nil || gotNil != nil {
			t.Fatalf("RecordEventEmission(nil, nil) = (%v, %v), want (nil, nil)", gotNil, err)
		}
	})
}

func TestTxBuffer_HappyPath_DeferUntilCommit(t *testing.T) {
	t.Parallel()

	rec, err := choreo.NewRecorder()
	if err != nil {
		t.Fatalf("NewRecorder: %v", err)
	}
	buf := trace.NewTxBuffer(rec, "ordering")

	cmdCtx := choreo.WithTraceState(context.Background(), choreo.TraceState{
		TraceID:       "tr-tx-1",
		CurrentStepID: "cmd-tx-1",
		FlowKey:       "checkout",
	})

	evt1Meta := map[string]any{"kind": "auto"}
	evt1Ctx, err := buf.RecordEventEmission(cmdCtx, "OrderPlaced", evt1Meta)
	if err != nil {
		t.Fatalf("RecordEventEmission evt1: %v", err)
	}
	evt1Meta["kind"] = "mutated-1"

	evt1State, ok := choreo.TraceStateFromContext(evt1Ctx)
	if !ok {
		t.Fatal("expected TraceState on evt1Ctx")
	}
	evt1UUID, err := uuid.Parse(evt1State.CurrentStepID)
	if err != nil {
		t.Fatalf("expected auto UUID on evt1Ctx, got %q: %v", evt1State.CurrentStepID, err)
	}
	if evt1State.TraceID != "tr-tx-1" || evt1State.FlowKey != "checkout" {
		t.Fatalf("unexpected evt1State: %+v", evt1State)
	}

	evt2Meta := map[string]any{"kind": "custom"}
	evt2Ctx, err := buf.RecordEventEmission(cmdCtx, "OrderConfirmed", evt2Meta, trace.WithEventStepID("  evt-tx-custom  "))
	if err != nil {
		t.Fatalf("RecordEventEmission evt2: %v", err)
	}
	evt2Meta["kind"] = "mutated-2"

	evt2State, ok := choreo.TraceStateFromContext(evt2Ctx)
	if !ok || evt2State.CurrentStepID != "evt-tx-custom" {
		t.Fatalf("unexpected evt2State: (%+v, %v)", evt2State, ok)
	}

	projMeta := map[string]any{"table": "orders"}
	buf.RecordProjectionUpdate(evt2Ctx, trace.ProjectionStep{
		Name:      "orders_view",
		ReadModel: "ordering.orders",
		Operation: "update",
		Delivery:  "  inline  ",
		Metadata:  projMeta,
	})
	projMeta["table"] = "mutated-proj"

	// Before Commit: recorder and evtKey lookups must be completely empty.
	if got := rec.RawNodes(); len(got) != 0 {
		t.Fatalf("expected zero raw nodes before Commit, got %+v", got)
	}
	if _, found := rec.LookupTraceState("evt:" + evt1State.CurrentStepID); found {
		t.Fatal("evt1 evtKey must not be bound before Commit")
	}
	if _, found := rec.LookupTraceState("evt:evt-tx-custom"); found {
		t.Fatal("evt2 evtKey must not be bound before Commit")
	}

	buf.Commit()

	// After Commit: ForEvent must resolve the buffered event state using evt1UUID and wire TraceID.
	rehydrated := trace.ForEvent(context.Background(), rec, store.PersistedEvent{
		EventID: evt1UUID,
		TraceID: store.NullString{String: "tr-tx-1", Valid: true},
	})
	rehydratedState, ok := choreo.TraceStateFromContext(rehydrated)
	if !ok || rehydratedState != evt1State {
		t.Fatalf("ForEvent after Commit = (%+v, %v), want (%+v, true)", rehydratedState, ok, evt1State)
	}
	// Missing wire TraceID must not be recovered from cached evtKey state.
	rehydratedNoTrace := trace.ForEvent(context.Background(), rec, store.PersistedEvent{EventID: evt1UUID})
	noTraceState, ok := choreo.TraceStateFromContext(rehydratedNoTrace)
	if !ok || noTraceState.TraceID != "" || noTraceState.CurrentStepID != evt1State.CurrentStepID || noTraceState.FlowKey != evt1State.FlowKey {
		t.Fatalf("ForEvent without wire TraceID = (%+v, %v), want empty TraceID with step=%q flow=%q", noTraceState, ok, evt1State.CurrentStepID, evt1State.FlowKey)
	}
	if bound2, found := rec.LookupTraceState("evt:evt-tx-custom"); !found || bound2 != evt2State {
		t.Fatalf("evt2 LookupTraceState = (%+v, %v), want (%+v, true)", bound2, found, evt2State)
	}

	raw := rec.RawNodes()
	if len(raw) != 3 {
		t.Fatalf("got %d raw nodes after Commit, want 3: %+v", len(raw), raw)
	}
	if raw[0].ID != evt1State.CurrentStepID || raw[0].ParentID != "cmd-tx-1" || raw[0].Kind != choreo.KindEvent {
		t.Fatalf("unexpected raw[0]: %+v", raw[0])
	}
	if raw[0].TraceID != "tr-tx-1" || raw[0].FlowKey != "checkout" || raw[0].Metadata["kind"] != "auto" || raw[0].Timestamp == "" {
		t.Fatalf("unexpected raw[0] fields: %+v", raw[0])
	}
	if raw[1].ID != "evt-tx-custom" || raw[1].ParentID != "cmd-tx-1" || raw[1].Kind != choreo.KindEvent {
		t.Fatalf("unexpected raw[1]: %+v", raw[1])
	}
	if raw[1].TraceID != "tr-tx-1" || raw[1].FlowKey != "checkout" || raw[1].Metadata["kind"] != "custom" || raw[1].Timestamp == "" {
		t.Fatalf("unexpected raw[1] fields: %+v", raw[1])
	}
	if raw[2].ParentID != "evt-tx-custom" || raw[2].Kind != choreo.KindProjection || raw[2].Name != "orders_view" {
		t.Fatalf("unexpected raw[2]: %+v", raw[2])
	}
	if raw[2].TraceID != "tr-tx-1" || raw[2].FlowKey != "checkout" || raw[2].ReadModel != "ordering.orders" {
		t.Fatalf("unexpected raw[2] causal fields: %+v", raw[2])
	}
	if raw[2].Operation != "update" || raw[2].Delivery != "inline" || raw[2].Metadata["table"] != "orders" || raw[2].Timestamp == "" {
		t.Fatalf("unexpected raw[2] projection fields: %+v", raw[2])
	}

	// Double Commit must be an idempotent no-op.
	buf.Commit()
	if got := len(rec.RawNodes()); got != 3 {
		t.Fatalf("expected 3 nodes after second Commit, got %d", got)
	}
}

func TestTxBuffer_DiscardAndRetryLoop(t *testing.T) {
	t.Parallel()

	t.Run("Discard prevents subsequent Commit from recording", func(t *testing.T) {
		t.Parallel()

		rec, err := choreo.NewRecorder()
		if err != nil {
			t.Fatalf("NewRecorder: %v", err)
		}
		buf := trace.NewTxBuffer(rec, "ordering")

		evtCtx, err := buf.RecordEventEmission(context.Background(), "OrderRolledBack", nil, trace.WithEventStepID("evt-rb-1"))
		if err != nil {
			t.Fatalf("RecordEventEmission: %v", err)
		}
		buf.RecordProjectionUpdate(evtCtx, trace.ProjectionStep{Name: "orders_view"})

		buf.Discard()
		buf.Discard() // idempotent
		buf.Commit()

		if got := rec.RawNodes(); len(got) != 0 {
			t.Fatalf("expected zero nodes after Discard+Commit, got %+v", got)
		}
		if _, found := rec.LookupTraceState("evt:evt-rb-1"); found {
			t.Fatal("discarded event evtKey must not be bound")
		}
	})

	t.Run("pgx.BeginFunc retry loop commits only final attempt", func(t *testing.T) {
		t.Parallel()

		rec, err := choreo.NewRecorder()
		if err != nil {
			t.Fatalf("NewRecorder: %v", err)
		}
		var lastBuf *trace.TxBuffer

		for attempt := 1; attempt <= 2; attempt++ {
			buf := trace.NewTxBuffer(rec, "ordering")
			stepID := "evt-attempt-1"
			if attempt == 2 {
				stepID = "evt-attempt-2"
			}
			evtCtx, emitErr := buf.RecordEventEmission(
				choreo.WithFlowKey(context.Background(), "retry-flow"),
				"OrderRetried",
				map[string]any{"attempt": attempt},
				trace.WithEventStepID(stepID),
			)
			if emitErr != nil {
				t.Fatalf("RecordEventEmission: %v", emitErr)
			}
			buf.RecordProjectionUpdate(evtCtx, trace.ProjectionStep{
				Name:      "orders_retry_view",
				ReadModel: "ordering.orders_retry",
				Delivery:  "  async  ",
			})
			if attempt == 1 {
				buf.Discard()
				continue
			}
			lastBuf = buf
		}
		lastBuf.Commit()

		raw := rec.RawNodes()
		if len(raw) != 2 {
			t.Fatalf("expected 2 nodes from final attempt, got %d: %+v", len(raw), raw)
		}
		if raw[0].ID != "evt-attempt-2" || raw[0].Metadata["attempt"] != 2 {
			t.Fatalf("unexpected committed event node: %+v", raw[0])
		}
		if raw[1].ParentID != "evt-attempt-2" || raw[1].Operation != "upsert" || raw[1].Delivery != "async" {
			t.Fatalf("unexpected committed projection node: %+v", raw[1])
		}
		if _, found := rec.LookupTraceState("evt:evt-attempt-1"); found {
			t.Fatal("discarded attempt 1 evtKey must not be bound")
		}
		if _, found := rec.LookupTraceState("evt:evt-attempt-2"); !found {
			t.Fatal("committed attempt 2 evtKey must be bound")
		}
	})
}

func TestTxBuffer_NilSafetyAndProjectionDefaults(t *testing.T) {
	t.Parallel()

	t.Run("nil receiver and nil recorder are safe no-ops", func(t *testing.T) {
		t.Parallel()

		type markerKey struct{}
		ctx := context.WithValue(context.Background(), markerKey{}, "keep")

		var nilBuf *trace.TxBuffer
		if got, err := nilBuf.RecordEventEmission(ctx, "Evt", nil, trace.WithEventStepID("e1")); err != nil || got != ctx {
			t.Fatalf("nil TxBuffer.RecordEventEmission = (%v, %v), want (ctx, nil)", got, err)
		}
		nilBuf.RecordProjectionUpdate(ctx, trace.ProjectionStep{Name: "proj"})
		nilBuf.Commit()
		nilBuf.Discard()

		emptyRecBuf := trace.NewTxBuffer(nil, "ordering")
		if got, err := emptyRecBuf.RecordEventEmission(ctx, "Evt", nil, trace.WithEventStepID("e2")); err != nil || got != ctx {
			t.Fatalf("NewTxBuffer(nil).RecordEventEmission = (%v, %v), want (ctx, nil)", got, err)
		}
		emptyRecBuf.RecordProjectionUpdate(ctx, trace.ProjectionStep{Name: "proj"})
		emptyRecBuf.Commit()
		emptyRecBuf.Discard()
	})

	t.Run("projection defaults operation to upsert and trims delivery", func(t *testing.T) {
		t.Parallel()

		rec, err := choreo.NewRecorder()
		if err != nil {
			t.Fatalf("NewRecorder: %v", err)
		}
		buf := trace.NewTxBuffer(rec, "ordering")
		buf.RecordProjectionUpdate(context.Background(), trace.ProjectionStep{
			Name:      "summary",
			ReadModel: "ordering.summary",
			Operation: "   ",
			Delivery:  "\tinline\n",
		})
		buf.Commit()

		raw := rec.RawNodes()
		if len(raw) != 1 {
			t.Fatalf("expected 1 node, got %d: %+v", len(raw), raw)
		}
		if raw[0].Kind != choreo.KindProjection || raw[0].Operation != "upsert" || raw[0].Delivery != "inline" {
			t.Fatalf("unexpected projection defaults: %+v", raw[0])
		}
	})

	t.Run("concurrent buffering and commits are race-free", func(t *testing.T) {
		t.Parallel()

		rec, err := choreo.NewRecorder()
		if err != nil {
			t.Fatalf("NewRecorder: %v", err)
		}
		buf := trace.NewTxBuffer(rec, "ordering")

		const writers = 8
		var wg sync.WaitGroup
		wg.Add(writers)
		for i := range writers {
			go func(idx int) {
				defer wg.Done()
				evtCtx, emitErr := buf.RecordEventEmission(context.Background(), "ConcurrentEvt", map[string]any{"idx": idx})
				if emitErr != nil {
					t.Errorf("RecordEventEmission: %v", emitErr)
					return
				}
				buf.RecordProjectionUpdate(evtCtx, trace.ProjectionStep{Name: "concurrent_proj"})
			}(i)
		}
		wg.Wait()

		var commitWG sync.WaitGroup
		commitWG.Add(4)
		for range 4 {
			go func() {
				defer commitWG.Done()
				buf.Commit()
			}()
		}
		commitWG.Wait()

		if got := len(rec.RawNodes()); got != writers*2 {
			t.Fatalf("expected %d nodes after concurrent buffer and commit, got %d", writers*2, got)
		}
	})
}

func TestWrapInlineProjection_StrictParentID(t *testing.T) {
	t.Parallel()

	t.Run("records EventID directly as ParentID when EventID is absent from recorder", func(t *testing.T) {
		t.Parallel()

		rec, err := choreo.NewRecorder()
		if err != nil {
			t.Fatalf("NewRecorder: %v", err)
		}
		cmdID := "cmd-parent-inline"
		rec.BoundedContext("ordering").RecordStep(choreo.WithTraceState(context.Background(), choreo.TraceState{
			TraceID: "tr-inline-missing-event",
			FlowKey: "inline-missing-event",
		}), &choreo.Step{
			StepID: cmdID,
			Kind:   choreo.KindCommand,
			Name:   "PlaceOrder",
		})

		ev := store.PersistedEvent{
			EventID:     uuid.New(),
			StreamType:  "Order",
			StreamID:    "ord-fb-1",
			EventType:   "OrderPlaced",
			TraceID:     store.NullString{String: "tr-inline-missing-event", Valid: true},
			CausationID: store.NullString{String: cmdID, Valid: true},
		}

		p, err := trace.WrapInlineProjection(rec, "ordering", "order_summaries", &fakeInlineProj{}, trace.WithProjectionName("inline_single"))
		if err != nil {
			t.Fatalf("WrapInlineProjection: %v", err)
		}
		if err := p.Handle(context.Background(), nil, ev); err != nil {
			t.Fatalf("WrapInlineProjection.Handle: %v", err)
		}

		bp, err := trace.WrapInlineBatchProjection(rec, "ordering", "order_summaries_batch", &fakeInlineBatchProj{}, trace.WithProjectionName("inline_batch"))
		if err != nil {
			t.Fatalf("WrapInlineBatchProjection: %v", err)
		}
		if err := bp.Handle(context.Background(), nil, []store.PersistedEvent{ev}); err != nil {
			t.Fatalf("WrapInlineBatchProjection.Handle: %v", err)
		}

		rawByName := make(map[string]choreo.RawNode)
		for _, n := range rec.RawNodes() {
			rawByName[n.Name] = n
		}
		for _, name := range []string{"inline_single", "inline_batch"} {
			raw := rawByName[name]
			if raw.ParentID != ev.EventID.String() {
				t.Fatalf("%s raw node ParentID=%q, want EventID %q", name, raw.ParentID, ev.EventID.String())
			}
		}
	})

	t.Run("links directly to recorded EventID parent", func(t *testing.T) {
		t.Parallel()

		rec, err := choreo.NewRecorder()
		if err != nil {
			t.Fatalf("NewRecorder: %v", err)
		}
		cmdID := "cmd-parent-present"
		evID := uuid.New()
		baseCtx := choreo.WithTraceState(context.Background(), choreo.TraceState{
			TraceID: "tr-inline-present",
			FlowKey: "inline-present",
		})
		cmdCtx, _ := rec.BoundedContext("ordering").RecordStepCtx(baseCtx, &choreo.Step{
			StepID: cmdID,
			Kind:   choreo.KindCommand,
			Name:   "PlaceOrder",
		})
		rec.BoundedContext("ordering").RecordStep(cmdCtx, &choreo.Step{
			StepID: evID.String(),
			Kind:   choreo.KindEvent,
			Name:   "OrderPlaced",
		})

		ev := store.PersistedEvent{
			EventID:     evID,
			StreamType:  "Order",
			StreamID:    "ord-fb-2",
			EventType:   "OrderPlaced",
			TraceID:     store.NullString{String: "tr-inline-present", Valid: true},
			CausationID: store.NullString{String: cmdID, Valid: true},
		}

		p, err := trace.WrapInlineProjection(rec, "ordering", "order_summaries", &fakeInlineProj{}, trace.WithProjectionName("inline_single"))
		if err != nil {
			t.Fatalf("WrapInlineProjection: %v", err)
		}
		if err := p.Handle(context.Background(), nil, ev); err != nil {
			t.Fatalf("WrapInlineProjection.Handle: %v", err)
		}

		bp, err := trace.WrapInlineBatchProjection(rec, "ordering", "order_summaries_batch", &fakeInlineBatchProj{}, trace.WithProjectionName("inline_batch"))
		if err != nil {
			t.Fatalf("WrapInlineBatchProjection: %v", err)
		}
		if err := bp.Handle(context.Background(), nil, []store.PersistedEvent{ev}); err != nil {
			t.Fatalf("WrapInlineBatchProjection.Handle: %v", err)
		}

		snap, err := rec.Compile()
		if err != nil {
			t.Fatalf("Compile: %v", err)
		}
		byName := make(map[string]choreo.Node, len(snap.Nodes))
		for _, n := range snap.Nodes {
			byName[n.Name] = n
		}
		evNode := byName["OrderPlaced"]
		for _, name := range []string{"inline_single", "inline_batch"} {
			got := byName[name]
			if got.ParentID != evNode.ID {
				t.Fatalf("%s compiled ParentID=%q, want event node %q", name, got.ParentID, evNode.ID)
			}
		}
	})
}

func TestTxBuffer_UsesRecorderClock(t *testing.T) {
	t.Parallel()

	base := time.Date(2026, time.December, 25, 12, 0, 0, 0, time.UTC)
	var ticks int
	rec, err := choreo.NewRecorder(choreo.WithRecorderClock(func() time.Time {
		ticks++
		return base.Add(time.Duration(ticks) * time.Second)
	}))
	if err != nil {
		t.Fatalf("NewRecorder: %v", err)
	}
	buf := trace.NewTxBuffer(rec, "ordering")

	evtCtx, err := buf.RecordEventEmission(context.Background(), "OrderPlaced", nil, trace.WithEventStepID("evt-clock-1"))
	if err != nil {
		t.Fatalf("RecordEventEmission: %v", err)
	}
	buf.RecordProjectionUpdate(evtCtx, trace.ProjectionStep{
		Name:      "orders_view",
		ReadModel: "ordering.orders",
	})
	buf.Commit()

	raw := rec.RawNodes()
	if len(raw) != 2 {
		t.Fatalf("got %d raw nodes, want 2: %+v", len(raw), raw)
	}
	wantEvtTS := base.Add(1 * time.Second).Format(time.RFC3339Nano)
	wantProjTS := base.Add(2 * time.Second).Format(time.RFC3339Nano)
	if raw[0].Timestamp != wantEvtTS {
		t.Fatalf("event Timestamp = %q, want %q", raw[0].Timestamp, wantEvtTS)
	}
	if raw[1].Timestamp != wantProjTS {
		t.Fatalf("projection Timestamp = %q, want %q", raw[1].Timestamp, wantProjTS)
	}
}

func TestCommandMiddleware_TraceIDDiscipline(t *testing.T) {
	t.Parallel()

	t.Run("missing ObservabilityMiddleware passes ctx unchanged without synthesizing TraceID", func(t *testing.T) {
		t.Parallel()

		rec, err := choreo.NewRecorder()
		if err != nil {
			t.Fatalf("NewRecorder: %v", err)
		}
		traceMW, err := trace.CommandMiddleware(rec, "ordering")
		if err != nil {
			t.Fatalf("CommandMiddleware: %v", err)
		}
		bus, err := command.NewBus(
			command.WithMiddleware(
				traceMW,
			),
		)
		if err != nil {
			t.Fatalf("NewBus: %v", err)
		}

		var gotState choreo.TraceState
		var hasState bool
		command.MustRegister(bus, command.Func[placeOrderCmd](func(ctx context.Context, _ placeOrderCmd) error {
			gotState, hasState = choreo.TraceStateFromContext(ctx)
			return nil
		}))

		rootCtx := choreo.WithFlowKey(context.Background(), "no-obs-flow")
		if err := bus.Dispatch(rootCtx, placeOrderCmd{OrderID: "ord-no-obs"}); err != nil {
			t.Fatalf("Dispatch: %v", err)
		}
		if hasState && (gotState.TraceID != "" || gotState.CurrentStepID != "") {
			t.Fatalf("CommandMiddleware synthesized TraceState without ObservabilityMiddleware: %+v", gotState)
		}
	})

	t.Run("empty obs.TraceID with CommandID does not bind fabricated TraceID to cmdKey", func(t *testing.T) {
		t.Parallel()

		rec, err := choreo.NewRecorder()
		if err != nil {
			t.Fatalf("NewRecorder: %v", err)
		}
		traceMW, err := trace.CommandMiddleware(rec, "ordering")
		if err != nil {
			t.Fatalf("CommandMiddleware: %v", err)
		}
		bus, err := command.NewBus(
			command.WithMiddleware(
				traceMW,
			),
		)
		if err != nil {
			t.Fatalf("NewBus: %v", err)
		}

		command.MustRegister(bus, command.Func[placeOrderCmd](func(ctx context.Context, _ placeOrderCmd) error {
			st, ok := choreo.TraceStateFromContext(ctx)
			if ok && st.TraceID != "" {
				return errors.New("fabricated TraceID leaked into handler context")
			}
			return nil
		}))

		ctx := cqrs.WithObservability(context.Background(), cqrs.Observability{
			CommandID: "cmd-no-trace",
		})
		if err := bus.Dispatch(ctx, placeOrderCmd{OrderID: "ord-cmd-only"}); err != nil {
			t.Fatalf("Dispatch: %v", err)
		}
		if st, ok := rec.LookupTraceState("cmd:cmd-no-trace"); ok {
			t.Fatalf("cmdKey must not be bound with fabricated TraceID, got %+v", st)
		}
	})

	t.Run("prefers obs.TraceID over policy state.TraceID when ContextWithEventCausation is omitted", func(t *testing.T) {
		t.Parallel()

		rec, err := choreo.NewRecorder()
		if err != nil {
			t.Fatalf("NewRecorder: %v", err)
		}
		obsMW, err := command.ObservabilityMiddleware()
		if err != nil {
			t.Fatalf("ObservabilityMiddleware: %v", err)
		}
		traceMW, err := trace.CommandMiddleware(rec, "payments")
		if err != nil {
			t.Fatalf("CommandMiddleware: %v", err)
		}
		bus, err := command.NewBus(
			command.WithMiddleware(
				obsMW,
				traceMW,
			),
		)
		if err != nil {
			t.Fatalf("NewBus: %v", err)
		}

		var gotObs cqrs.Observability
		var gotState choreo.TraceState
		command.MustRegister(bus, command.Func[placeOrderCmd](func(ctx context.Context, _ placeOrderCmd) error {
			gotObs, _ = cqrs.ObservabilityFromContext(ctx)
			gotState, _ = choreo.TraceStateFromContext(ctx)
			return nil
		}))

		policyTraceID := "trace-from-policy"
		policyCtx := choreo.WithTraceState(context.Background(), choreo.TraceState{
			TraceID:       policyTraceID,
			CurrentStepID: "policy-step-1",
			FlowKey:       "broken-causation-flow",
		})
		// Dispatch without cqrspostgres.ContextWithEventCausation so ObservabilityMiddleware
		// mints a fresh TraceID != policyTraceID.
		if err := bus.Dispatch(policyCtx, placeOrderCmd{OrderID: "ord-broken"}); err != nil {
			t.Fatalf("Dispatch: %v", err)
		}
		if gotObs.TraceID == "" || gotObs.TraceID == policyTraceID {
			t.Fatalf("expected ObservabilityMiddleware to mint distinct TraceID, got %q", gotObs.TraceID)
		}
		if gotState.TraceID != gotObs.TraceID {
			t.Fatalf("handler TraceState.TraceID = %q, want obs.TraceID %q (must not revert to policy TraceID %q)",
				gotState.TraceID, gotObs.TraceID, policyTraceID)
		}
		bound, ok := rec.LookupTraceState("cmd:" + gotObs.CommandID)
		if !ok || bound.TraceID != gotObs.TraceID {
			t.Fatalf("bound cmdKey TraceState = (ok=%v, %+v), want TraceID %q", ok, bound, gotObs.TraceID)
		}
		var sawCmd bool
		for _, n := range rec.RawNodes() {
			if n.Kind == choreo.KindCommand && n.Name == "placeOrderCmd" {
				sawCmd = true
				if n.TraceID != gotObs.TraceID {
					t.Fatalf("recorded command TraceID = %q, want obs.TraceID %q", n.TraceID, gotObs.TraceID)
				}
			}
		}
		if !sawCmd {
			t.Fatal("missing recorded placeOrderCmd node")
		}
	})

	t.Run("inbound external without obs.TraceID keeps ACL root TraceID", func(t *testing.T) {
		t.Parallel()

		rec, err := choreo.NewRecorder()
		if err != nil {
			t.Fatalf("NewRecorder: %v", err)
		}
		traceMW, err := trace.CommandMiddleware(rec, "payments")
		if err != nil {
			t.Fatalf("CommandMiddleware: %v", err)
		}
		bus, err := command.NewBus(
			command.WithMiddleware(
				traceMW,
			),
		)
		if err != nil {
			t.Fatalf("NewBus: %v", err)
		}

		var gotState choreo.TraceState
		command.MustRegister(bus, command.Func[placeOrderCmd](func(ctx context.Context, _ placeOrderCmd) error {
			gotState, _ = choreo.TraceStateFromContext(ctx)
			return nil
		}))

		var inboundTraceID string
		err = trace.RunInboundExternal(context.Background(), rec, "payments", "Stripe", func(aclCtx context.Context) error {
			aclState, _ := choreo.TraceStateFromContext(aclCtx)
			inboundTraceID = aclState.TraceID
			return bus.Dispatch(aclCtx, placeOrderCmd{OrderID: "ord-ext"})
		})
		if err != nil {
			t.Fatalf("RunInboundExternal: %v", err)
		}
		if inboundTraceID == "" || gotState.TraceID != inboundTraceID {
			t.Fatalf("inbound external command TraceID = %q, want ACL root TraceID %q", gotState.TraceID, inboundTraceID)
		}
	})
}
