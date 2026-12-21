package trace_test

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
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

	rec := choreo.NewRecorder()
	rawStore := &fakeEventStore{}
	wrappedStore := trace.WrapEventStore(rec, "ordering", rawStore)
	inlineProj := trace.WrapInlineProjection(rec, "ordering", "ordering.order_summaries", &fakeInlineProj{})

	bus, err := command.NewBus(
		command.WithMiddleware(
			command.ObservabilityMiddleware(),
			trace.CommandMiddleware(rec, "ordering"),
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
	st, srErr := wrappedStore.ReadStream(context.Background(), nil, "Order", "ord-1", nil, nil)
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

func TestCommandMiddleware_RecordsMaskedRejection(t *testing.T) {
	t.Parallel()

	rec := choreo.NewRecorder()
	domainErr := errors.New("insufficient inventory")
	bus, err := command.NewBus(
		command.WithMaskRejections(),
		command.WithMiddleware(
			command.ObservabilityMiddleware(),
			trace.CommandMiddleware(rec, "ordering"),
		),
	)
	if err != nil {
		t.Fatalf("NewBus: %v", err)
	}
	command.MustRegister(bus, command.Func[placeOrderCmd](func(_ context.Context, _ placeOrderCmd) error {
		return command.Reject(domainErr)
	}))

	// Configured masking policy returns nil to Dispatch caller, yet CommandMiddleware observes raw error.
	if dispErr := bus.Dispatch(choreo.WithFlowKey(context.Background(), "masked-rej"), placeOrderCmd{OrderID: "ord-2"}); dispErr != nil {
		t.Fatalf("expected masked nil error, got %v", dispErr)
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

	rec := choreo.NewRecorder()
	reg := consumer.NewRegistry()

	bus, err := command.NewBus(
		command.WithMiddleware(
			command.ObservabilityMiddleware(),
			trace.CommandMiddleware(rec, "payments"),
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

	reactor := trace.WrapReactor(rec, "payments", &stubReact{
		fn: func(ctx context.Context, ev store.PersistedEvent) error {
			// Intentionally forget ContextWithEventCausation on first test pass to prove trace
			// never masks missing production causation wiring!
			if err := bus.Dispatch(ctx, placeOrderCmd{OrderID: ev.StreamID}); err != nil {
				return err
			}
			// Now call with real production ContextWithEventCausation.
			return bus.Dispatch(cqrspostgres.ContextWithEventCausation(ctx, ev), placeOrderCmd{OrderID: ev.StreamID})
		},
	})

	for _, h := range []any{
		trace.WrapTxProjection(rec, "ordering", &stubTxProj{}, trace.WithReadModel("orders_view")),
		trace.WrapTxBatchProjection(rec, "ordering", &stubTxB{}, trace.WithOperation("insert")),
		trace.WrapDetachedProjection(rec, "ordering", &stubDet{}),
		trace.WrapDetachedBatchProjection(rec, "ordering", &stubDetB{}),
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
	emittedCtx := trace.RecordEventEmission(context.Background(), rec, "ordering", "OrderUpdated", nil)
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

	rec := choreo.NewRecorder()
	rawStore := &fakeEventStore{}
	wrappedStore := trace.WrapEventStore(rec, "ordering", rawStore)

	orderingBus, err := command.NewBus(
		command.WithMiddleware(
			command.ObservabilityMiddleware(),
			trace.CommandMiddleware(rec, "ordering", trace.WithActorExtractor(actorFrom)),
		),
	)
	if err != nil {
		t.Fatalf("NewBus ordering: %v", err)
	}
	paymentsBus, err := command.NewBus(
		command.WithMiddleware(
			command.ObservabilityMiddleware(),
			trace.CommandMiddleware(rec, "payments", trace.WithActorExtractor(actorFrom)),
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
	reactor := trace.WrapReactor(rec, "payments", &stubReact{
		fn: func(ctx context.Context, pe store.PersistedEvent) error {
			// Even if the consumer context still carried an actor value, downstream
			// policy commands have a causal parent step and MUST stay actor-less.
			return paymentsBus.Dispatch(cqrspostgres.ContextWithEventCausation(withActor(ctx, "Customer"), pe), internalCmd{OrderID: pe.StreamID})
		},
	})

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

	rec := choreo.NewRecorder()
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

	asyncProj := trace.WrapTxProjection(rec, "ordering", &stubTxProj{}, trace.WithReadModel("ordering.orders"))
	if err := asyncProj.Handle(context.Background(), nil, ev); err != nil {
		t.Fatalf("asyncProj.Handle: %v", err)
	}

	namedProj := trace.WrapTxProjection(
		rec,
		"ordering",
		&stubTxProj{},
		trace.WithProjectionName("order_board"),
		trace.WithReadModel("ordering.order_board"),
	)
	if err := namedProj.Handle(context.Background(), nil, ev); err != nil {
		t.Fatalf("namedProj.Handle: %v", err)
	}

	inlineProj := trace.WrapInlineProjection(rec, "ordering", "ordering.inline_orders", &fakeInlineProj{})
	if err := inlineProj.Handle(context.Background(), nil, ev); err != nil {
		t.Fatalf("inlineProj.Handle: %v", err)
	}

	defaultReactor := trace.WrapReactor(rec, "ordering", &namedStubReactor{name: "EmailPolicy"})
	if err := defaultReactor.React(context.Background(), ev); err != nil {
		t.Fatalf("defaultReactor.React: %v", err)
	}

	namedReactor := trace.WrapReactor(
		rec,
		"ordering",
		&namedStubReactor{name: "internal_webhook_handler"},
		trace.WithPolicyName("WebhookPolicy"),
	)
	if err := namedReactor.React(context.Background(), ev); err != nil {
		t.Fatalf("namedReactor.React: %v", err)
	}

	var relaySawParent bool
	relayReactor := trace.WrapReactor(rec, "ordering", &namedStubReactor{
		name: "RelayBridge",
		fn: func(ctx context.Context, _ store.PersistedEvent) error {
			st, ok := choreo.TraceStateFromContext(ctx)
			relaySawParent = ok && st.CurrentStepID == ev.EventID.String()
			return nil
		},
	}, trace.WithReactorAsRelay())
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

	rec := choreo.NewRecorder()
	bus, err := command.NewBus(
		command.WithMiddleware(
			command.ObservabilityMiddleware(),
			trace.RoutedCommandMiddleware(rec, func(cmd any) string {
				switch cmd.(type) {
				case placeOrderCmd:
					return "ordering"
				case capturePaymentCmd:
					return "payments"
				default:
					return ""
				}
			}),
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

	rec := choreo.NewRecorder()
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

	// Named override replaces inner.Name() without breaking default 4-arg callers.
	p := trace.WrapInlineProjection(
		rec,
		"expense",
		"expense.expense_claims",
		&fakeInlineProj{},
		trace.WithProjectionName("expense_claims"),
		trace.WithOperation("update"),
	)
	if err := p.Handle(ctx, nil, ev); err != nil {
		t.Fatalf("WrapInlineProjection.Handle: %v", err)
	}

	bp := trace.WrapInlineBatchProjection(
		rec,
		"expense",
		"expense.expense_claims_batch",
		&fakeInlineBatchProj{},
		trace.WithProjectionName("expense_claims_batch"),
		trace.WithReadModel("expense.claims_read"),
		trace.WithOperation("upsert"),
	)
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

	rec := choreo.NewRecorder()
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

	// Nil guards return inner unchanged (or nil when inner is nil).
	inner := &fakeInlineProj{}
	innerBatch := &fakeInlineBatchProj{}
	if got := trace.WrapInlineProjection(nil, "expense", "m", inner, trace.WithProjectionName("x")); got != inner {
		t.Fatalf("WrapInlineProjection(nil rec) did not return inner")
	}
	if got := trace.WrapInlineProjection(rec, "expense", "m", nil, trace.WithProjectionName("x")); got != nil {
		t.Fatalf("WrapInlineProjection(nil inner) = %v, want nil", got)
	}
	if got := trace.WrapInlineBatchProjection(nil, "expense", "m", innerBatch, trace.WithProjectionName("x")); got != innerBatch {
		t.Fatalf("WrapInlineBatchProjection(nil rec) did not return inner")
	}
	if got := trace.WrapInlineBatchProjection(rec, "expense", "m", nil, trace.WithProjectionName("x")); got != nil {
		t.Fatalf("WrapInlineBatchProjection(nil inner) = %v, want nil", got)
	}

	// Default 4-arg batch wrapper preserves inner.Name(), defaults op to upsert, and ignores blank readModel.
	bpDefault := trace.WrapInlineBatchProjection(rec, "expense", "   ", innerBatch)
	if err := bpDefault.Handle(ctx, nil, []store.PersistedEvent{ev}); err != nil {
		t.Fatalf("bpDefault.Handle: %v", err)
	}

	// WithReadModel alone preserves inner.Name() while overriding ReadModel; nil opt & blank op are handled safely.
	pModelOnly := trace.WrapInlineProjection(
		rec,
		"expense",
		"ignored.model",
		inner,
		nil,
		trace.WithReadModel("expense.custom_model"),
		trace.WithOperation("   "),
	)
	if err := pModelOnly.Handle(ctx, nil, ev); err != nil {
		t.Fatalf("pModelOnly.Handle: %v", err)
	}

	// Blank inner.Name() and blank readModel fall back to default names.
	pFallback := trace.WrapInlineProjection(rec, "expense", "", &unnamedInlineProj{})
	if err := pFallback.Handle(ctx, nil, ev); err != nil {
		t.Fatalf("pFallback.Handle: %v", err)
	}
	bpFallback := trace.WrapInlineBatchProjection(rec, "expense", "   ", &unnamedInlineBatchProj{})
	if err := bpFallback.Handle(ctx, nil, []store.PersistedEvent{ev}); err != nil {
		t.Fatalf("bpFallback.Handle: %v", err)
	}

	// Empty batch invokes inner and emits no extra projection node.
	emptyCalled := 0
	bpEmpty := trace.WrapInlineBatchProjection(rec, "expense", "empty_model", &unnamedInlineBatchProj{
		fn: func() error { emptyCalled++; return nil },
	}, trace.WithProjectionName("never_recorded"))
	if err := bpEmpty.Handle(ctx, nil, nil); err != nil {
		t.Fatalf("bpEmpty.Handle: %v", err)
	}
	if emptyCalled != 1 {
		t.Fatalf("empty batch inner called %d times, want 1", emptyCalled)
	}

	// Inner error propagation records rejected outcome and error text.
	wantErr := errors.New("db write failed")
	pErr := trace.WrapInlineProjection(rec, "expense", "err_model", &unnamedInlineProj{err: wantErr}, trace.WithProjectionName("err_inline"))
	if err := pErr.Handle(ctx, nil, ev); !errors.Is(err, wantErr) {
		t.Fatalf("pErr.Handle err = %v, want %v", err, wantErr)
	}
	bpErr := trace.WrapInlineBatchProjection(rec, "expense", "err_batch_model", &unnamedInlineBatchProj{
		fn: func() error { return wantErr },
	}, trace.WithProjectionName("err_batch"))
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

	if got := byName["expense.expense_claims_batch.v1"]; got.ReadModel != "expense.expense_claims_batch.v1" || got.Operation != "upsert" {
		t.Fatalf("bpDefault node = %+v", got)
	}
	if got := byName[inner.Name()]; got.ReadModel != "expense.custom_model" || got.Operation != "upsert" {
		t.Fatalf("pModelOnly node = %+v", got)
	}
	if got := byName["InlineProjection"]; got.ReadModel != "expense.InlineProjection" || got.Operation != "upsert" {
		t.Fatalf("pFallback node = %+v", got)
	}
	if got := byName["InlineBatchProjection"]; got.ReadModel != "expense.InlineBatchProjection" || got.Operation != "upsert" {
		t.Fatalf("bpFallback node = %+v", got)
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

func TestWrapInlineProjection_NormalizesReadModel(t *testing.T) {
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
			name:          "bare readModel prefixed with bc",
			bc:            "ordering",
			readModel:     "order_summaries",
			wantNodeName:  "order_summary",
			wantReadModel: "ordering.order_summaries",
		},
		{
			name:          "already qualified with bc left unchanged",
			bc:            "ordering",
			readModel:     "ordering.order_summaries",
			wantNodeName:  "order_summary",
			wantReadModel: "ordering.order_summaries",
		},
		{
			name:          "already qualified with custom schema left unchanged",
			bc:            "ordering",
			readModel:     "custom_schema.order_summaries",
			wantNodeName:  "order_summary",
			wantReadModel: "custom_schema.order_summaries",
		},
		{
			name:          "WithReadModel bare override normalized",
			bc:            "ordering",
			readModel:     "ignored.table",
			opts:          []trace.ConsumerOption{trace.WithReadModel("order_summaries")},
			wantNodeName:  "order_summary",
			wantReadModel: "ordering.order_summaries",
		},
		{
			name:          "empty readModel with WithProjectionName normalized",
			bc:            "ordering",
			readModel:     "",
			opts:          []trace.ConsumerOption{trace.WithProjectionName("order_summaries")},
			wantNodeName:  "order_summaries",
			wantReadModel: "ordering.order_summaries",
		},
		{
			name:          "empty bc leaves bare readModel without leading dot",
			bc:            "",
			readModel:     "order_summaries",
			wantNodeName:  "order_summary",
			wantReadModel: "order_summaries",
		},
		{
			name:          "whitespace bc leaves bare readModel without leading dot",
			bc:            "   ",
			readModel:     "order_summaries",
			wantNodeName:  "order_summary",
			wantReadModel: "order_summaries",
		},
		{
			name:          "batch projection bare readModel normalized",
			bc:            "ordering",
			readModel:     "order_summaries_batch",
			batch:         true,
			wantNodeName:  "expense.expense_claims_batch.v1",
			wantReadModel: "ordering.order_summaries_batch",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			rec := choreo.NewRecorder()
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

			if tc.batch {
				bp := trace.WrapInlineBatchProjection(rec, tc.bc, tc.readModel, &fakeInlineBatchProj{}, tc.opts...)
				if err := bp.Handle(ctx, nil, []store.PersistedEvent{ev}); err != nil {
					t.Fatalf("Handle batch: %v", err)
				}
			} else {
				p := trace.WrapInlineProjection(rec, tc.bc, tc.readModel, &fakeInlineProj{}, tc.opts...)
				if err := p.Handle(ctx, nil, ev); err != nil {
					t.Fatalf("Handle: %v", err)
				}
			}

			snap, err := rec.Compile()
			if err != nil {
				t.Fatalf("Compile: %v", err)
			}
			if len(snap.Nodes) != 1 {
				t.Fatalf("got %d nodes, want 1: %+v", len(snap.Nodes), snap.Nodes)
			}
			got := snap.Nodes[0]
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
