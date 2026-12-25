package trace_test

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"uuid"

	"github.com/jackc/pgx/v5"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/choreo/trace"
	"eventsalsa.dev/cqrs"
	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/store"
)

func capturePanic(fn func()) (recovered any) {
	defer func() {
		recovered = recover()
	}()
	fn()
	return nil
}

type parityEventStore struct {
	fakeEventStore
	appendErr  error
	panicVal   any
	staged     []store.Event
	commitRows []store.Event
}

func (s *parityEventStore) Append(
	ctx context.Context,
	tx pgx.Tx,
	exp store.ExpectedVersion,
	events []store.Event,
) (store.AppendResult, error) {
	if s.panicVal != nil {
		panic(s.panicVal)
	}
	if s.appendErr != nil {
		return store.AppendResult{}, s.appendErr
	}
	res, err := s.fakeEventStore.Append(ctx, tx, exp, events)
	if err != nil {
		return res, err
	}
	if tx == nil {
		s.commitRows = append(s.commitRows, events...)
		return res, nil
	}
	s.staged = append(s.staged, events...)
	return res, nil
}

type parityTx struct {
	pgx.Tx
	onCommit   func() error
	onRollback func() error
}

func (t *parityTx) Commit(context.Context) error {
	if t.onCommit != nil {
		return t.onCommit()
	}
	return nil
}

func (t *parityTx) Rollback(context.Context) error {
	if t.onRollback != nil {
		return t.onRollback()
	}
	return nil
}

type parityTxBeginner struct {
	store     *parityEventStore
	commitErr error
}

func (b *parityTxBeginner) BeginTx(context.Context, pgx.TxOptions) (pgx.Tx, error) {
	return &parityTx{
		onCommit: func() error {
			if b.commitErr != nil {
				b.store.staged = nil
				return b.commitErr
			}
			b.store.commitRows = append(b.store.commitRows, b.store.staged...)
			b.store.staged = nil
			return nil
		},
		onRollback: func() error {
			b.store.staged = nil
			return nil
		},
	}, nil
}

func TestParity_EventStoreAppend(t *testing.T) {
	t.Parallel()

	fixedID := uuid.New()
	traceID := uuid.New().String()
	cmdID := uuid.New().String()
	input := []store.Event{
		{
			EventID:      fixedID,
			StreamType:   "Order",
			StreamID:     "ord-parity-1",
			EventType:    "OrderPlaced",
			EventVersion: 1,
			Payload:      []byte(`{"total":42}`),
			Metadata:     []byte(`{"source":"api"}`),
			TraceID:      store.NullString{String: traceID, Valid: true},
			CausationID:  store.NullString{String: cmdID, Valid: true},
		},
		{
			EventID:      uuid.New(),
			StreamType:   "Order",
			StreamID:     "ord-parity-2",
			EventType:    "OrderCreated",
			EventVersion: 1,
		},
	}
	ctx := choreo.WithTraceState(context.Background(), choreo.TraceState{
		TraceID:       "state-trace",
		CurrentStepID: "state-step",
		FlowKey:       "parity-flow",
	})
	ctx = cqrs.WithObservability(ctx, cqrs.Observability{
		TraceID:     "obs-trace",
		CommandID:   "obs-cmd",
		CausationID: "obs-cause",
	})

	t.Run("persisted rows identical", func(t *testing.T) {
		t.Parallel()

		rawA := &parityEventStore{}
		rawB := &parityEventStore{}
		recB, err := choreo.NewRecorder()
		if err != nil {
			t.Fatalf("NewRecorder: %v", err)
		}
		wrappedB := trace.WrapEventStore(recB, "ordering", rawB)

		resA, errA := rawA.Append(ctx, nil, store.NoStream(), input)
		resB, errB := wrappedB.Append(ctx, nil, store.NoStream(), input)
		if !errors.Is(errA, errB) {
			t.Fatalf("err mismatch: unwrapped=%v wrapped=%v", errA, errB)
		}
		if !reflect.DeepEqual(rawA.appended, rawB.appended) {
			t.Fatalf("persisted rows differ:\nunwrapped=%+v\nwrapped=%+v", rawA.appended, rawB.appended)
		}
		if !reflect.DeepEqual(resA, resB) {
			t.Fatalf("AppendResult differs:\nunwrapped=%+v\nwrapped=%+v", resA, resB)
		}
	})

	t.Run("errors identical", func(t *testing.T) {
		t.Parallel()

		boom := errors.New("optimistic concurrency conflict")
		rawA := &parityEventStore{appendErr: boom}
		rawB := &parityEventStore{appendErr: boom}
		recB, err := choreo.NewRecorder()
		if err != nil {
			t.Fatalf("NewRecorder: %v", err)
		}
		wrappedB := trace.WrapEventStore(recB, "ordering", rawB)

		_, errA := rawA.Append(ctx, nil, store.NoStream(), input)
		_, errB := wrappedB.Append(ctx, nil, store.NoStream(), input)
		if !errors.Is(errA, boom) || !errors.Is(errB, boom) {
			t.Fatalf("error mismatch: unwrapped=%v wrapped=%v want=%v", errA, errB, boom)
		}
	})

	t.Run("panics propagate identically", func(t *testing.T) {
		t.Parallel()

		rawA := &parityEventStore{panicVal: "store boom"}
		rawB := &parityEventStore{panicVal: "store boom"}
		recB, err := choreo.NewRecorder()
		if err != nil {
			t.Fatalf("NewRecorder: %v", err)
		}
		wrappedB := trace.WrapEventStore(recB, "ordering", rawB)

		pA := capturePanic(func() {
			if _, err := rawA.Append(ctx, nil, store.NoStream(), input); err != nil {
				t.Errorf("unwrapped Append: %v", err)
			}
		})
		pB := capturePanic(func() {
			if _, err := wrappedB.Append(ctx, nil, store.NoStream(), input); err != nil {
				t.Errorf("wrapped Append: %v", err)
			}
		})
		if pA != pB || pA != "store boom" {
			t.Fatalf("panic mismatch: unwrapped=%v wrapped=%v", pA, pB)
		}
	})
}

func TestParity_CommandMiddleware(t *testing.T) {
	t.Parallel()

	type cmdOutcome struct {
		err      error
		panicVal any
		obs      cqrs.Observability
		hasObs   bool
	}

	run := func(t *testing.T, wrapped, withObs, strictOpaque bool, handlerErr error, panicVal any) cmdOutcome {
		t.Helper()

		var mws []command.Middleware
		if withObs {
			obsMW, err := command.ObservabilityMiddleware()
			if err != nil {
				t.Fatalf("ObservabilityMiddleware: %v", err)
			}
			mws = append(mws, obsMW)
		}
		if wrapped {
			rec, err := choreo.NewRecorder()
			if err != nil {
				t.Fatalf("NewRecorder: %v", err)
			}
			traceMW, err := trace.CommandMiddleware(rec, "ordering")
			if err != nil {
				t.Fatalf("CommandMiddleware: %v", err)
			}
			mws = append(mws, traceMW)
		}
		var opts []command.BusOption
		if len(mws) > 0 {
			opts = append(opts, command.WithMiddleware(mws...))
		}
		if strictOpaque {
			opts = append(opts, command.WithStrictOpaqueDispatch(func(context.Context, any, error) {}))
		}
		bus, err := command.NewBus(opts...)
		if err != nil {
			t.Fatalf("NewBus: %v", err)
		}
		var out cmdOutcome
		command.MustRegister(bus, command.Func[placeOrderCmd](func(ctx context.Context, _ placeOrderCmd) error {
			out.obs, out.hasObs = cqrs.ObservabilityFromContext(ctx)
			if panicVal != nil {
				panic(panicVal)
			}
			return handlerErr
		}))
		out.panicVal = capturePanic(func() {
			out.err = bus.Dispatch(context.Background(), placeOrderCmd{OrderID: "ord-p"})
		})
		return out
	}

	domainErr := errors.New("insufficient funds")
	cases := []struct {
		name         string
		withObs      bool
		strictOpaque bool
		handlerErr   error
		panicVal     any
	}{
		{name: "success with obs", withObs: true},
		{name: "success without obs", withObs: false},
		{name: "plain error", withObs: true, handlerErr: domainErr},
		{name: "passthrough rejection", withObs: true, handlerErr: command.Reject(domainErr)},
		{name: "strict opaque rejection", withObs: true, strictOpaque: true, handlerErr: command.Reject(domainErr)},
		{name: "strict opaque plain error", withObs: true, strictOpaque: true, handlerErr: domainErr},
		{name: "panic propagation", withObs: true, panicVal: "handler boom"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			unwrapped := run(t, false, tc.withObs, tc.strictOpaque, tc.handlerErr, tc.panicVal)
			wrapped := run(t, true, tc.withObs, tc.strictOpaque, tc.handlerErr, tc.panicVal)

			if (unwrapped.err == nil) != (wrapped.err == nil) || (unwrapped.err != nil && unwrapped.err.Error() != wrapped.err.Error()) {
				t.Fatalf("err mismatch: unwrapped=%v wrapped=%v", unwrapped.err, wrapped.err)
			}
			if unwrapped.panicVal != wrapped.panicVal {
				t.Fatalf("panic mismatch: unwrapped=%v wrapped=%v", unwrapped.panicVal, wrapped.panicVal)
			}
			if unwrapped.hasObs != wrapped.hasObs {
				t.Fatalf("hasObs mismatch: unwrapped=%v wrapped=%v", unwrapped.hasObs, wrapped.hasObs)
			}
			if !tc.withObs && (wrapped.obs != (cqrs.Observability{})) {
				t.Fatalf("wrapped unexpectedly populated Observability: %+v", wrapped.obs)
			}
		})
	}
}

type parityReactor struct {
	name     string
	err      error
	panicVal any
}

func (r *parityReactor) Name() string { return r.name }

//nolint:gocritic // interface method signature requires value store.PersistedEvent
func (r *parityReactor) React(context.Context, store.PersistedEvent) error {
	if r.panicVal != nil {
		panic(r.panicVal)
	}
	return r.err
}

type parityTxReactor struct {
	name     string
	err      error
	panicVal any
}

func (r *parityTxReactor) Name() string { return r.name }

//nolint:gocritic // interface method signature requires value store.PersistedEvent
func (r *parityTxReactor) React(context.Context, pgx.Tx, store.PersistedEvent) error {
	if r.panicVal != nil {
		panic(r.panicVal)
	}
	return r.err
}

type parityTxProj struct {
	name     string
	err      error
	panicVal any
}

func (p *parityTxProj) Name() string { return p.name }

//nolint:gocritic // interface method signature requires value store.PersistedEvent
func (p *parityTxProj) Handle(context.Context, pgx.Tx, store.PersistedEvent) error {
	if p.panicVal != nil {
		panic(p.panicVal)
	}
	return p.err
}

type parityTxBatchProj struct {
	name     string
	err      error
	panicVal any
}

func (p *parityTxBatchProj) Name() string { return p.name }
func (p *parityTxBatchProj) Handle(context.Context, pgx.Tx, []store.PersistedEvent) error {
	if p.panicVal != nil {
		panic(p.panicVal)
	}
	return p.err
}

type parityDetProj struct {
	name     string
	err      error
	panicVal any
}

func (p *parityDetProj) Name() string { return p.name }

//nolint:gocritic // interface method signature requires value store.PersistedEvent
func (p *parityDetProj) Handle(context.Context, store.PersistedEvent) error {
	if p.panicVal != nil {
		panic(p.panicVal)
	}
	return p.err
}

type parityDetBatchProj struct {
	name     string
	err      error
	panicVal any
}

func (p *parityDetBatchProj) Name() string { return p.name }
func (p *parityDetBatchProj) Handle(context.Context, []store.PersistedEvent) error {
	if p.panicVal != nil {
		panic(p.panicVal)
	}
	return p.err
}

func TestParity_ConsumerAndProjectionWrappers(t *testing.T) {
	t.Parallel()

	pe := store.PersistedEvent{
		EventID:      uuid.New(),
		StreamType:   "Order",
		StreamID:     "ord-cp-1",
		EventType:    "OrderPlaced",
		EventVersion: 1,
	}
	batch := []store.PersistedEvent{pe}
	boom := errors.New("handler failed")
	panicMsg := "handler panicked"

	assertParity := func(t *testing.T, name string, unwrapped, wrapped func() error, wantErr error, wantPanic any) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var errU, errW error
			pU := capturePanic(func() { errU = unwrapped() })
			pW := capturePanic(func() { errW = wrapped() })
			if !errors.Is(errU, wantErr) || !errors.Is(errW, wantErr) {
				t.Fatalf("err mismatch: unwrapped=%v wrapped=%v want=%v", errU, errW, wantErr)
			}
			if pU != wantPanic || pW != wantPanic {
				t.Fatalf("panic mismatch: unwrapped=%v wrapped=%v want=%v", pU, pW, wantPanic)
			}
		})
	}

	rec, recErr := choreo.NewRecorder()

	if recErr != nil {

		t.Fatalf("NewRecorder: %v", recErr)

	}

	for _, tc := range []struct {
		name     string
		err      error
		panicVal any
	}{
		{name: "error", err: boom},
		{name: "panic", panicVal: panicMsg},
	} {
		rU := &parityReactor{name: "r", err: tc.err, panicVal: tc.panicVal}
		rW, err := trace.WrapReactor(rec, "bc", rU)
		if err != nil {
			t.Fatalf("WrapReactor: %v", err)
		}
		assertParity(t, "Reactor/"+tc.name,
			func() error { return rU.React(context.Background(), pe) },
			func() error { return rW.React(context.Background(), pe) },
			tc.err, tc.panicVal,
		)

		trU := &parityTxReactor{name: "tr", err: tc.err, panicVal: tc.panicVal}
		trW, err := trace.WrapTxReactor(rec, "bc", trU)
		if err != nil {
			t.Fatalf("WrapTxReactor: %v", err)
		}
		assertParity(t, "TxReactor/"+tc.name,
			func() error { return trU.React(context.Background(), nil, pe) },
			func() error { return trW.React(context.Background(), nil, pe) },
			tc.err, tc.panicVal,
		)

		ipU := &parityTxProj{name: "ip", err: tc.err, panicVal: tc.panicVal}
		ipW, err := trace.WrapInlineProjection(rec, "bc", "model", ipU)
		if err != nil {
			t.Fatalf("WrapInlineProjection: %v", err)
		}
		assertParity(t, "InlineProjection/"+tc.name,
			func() error { return ipU.Handle(context.Background(), nil, pe) },
			func() error { return ipW.Handle(context.Background(), nil, pe) },
			tc.err, tc.panicVal,
		)

		ibpU := &parityTxBatchProj{name: "ibp", err: tc.err, panicVal: tc.panicVal}
		ibpW, err := trace.WrapInlineBatchProjection(rec, "bc", "model", ibpU)
		if err != nil {
			t.Fatalf("WrapInlineBatchProjection: %v", err)
		}
		assertParity(t, "InlineBatchProjection/"+tc.name,
			func() error { return ibpU.Handle(context.Background(), nil, batch) },
			func() error { return ibpW.Handle(context.Background(), nil, batch) },
			tc.err, tc.panicVal,
		)

		tpU := &parityTxProj{name: "tp", err: tc.err, panicVal: tc.panicVal}
		tpW, err := trace.WrapTxProjection(rec, "bc", tpU, trace.WithReadModel("bc.tp"))
		if err != nil {
			t.Fatalf("WrapTxProjection: %v", err)
		}
		assertParity(t, "TxProjection/"+tc.name,
			func() error { return tpU.Handle(context.Background(), nil, pe) },
			func() error { return tpW.Handle(context.Background(), nil, pe) },
			tc.err, tc.panicVal,
		)

		dpU := &parityDetProj{name: "dp", err: tc.err, panicVal: tc.panicVal}
		dpW, err := trace.WrapDetachedProjection(rec, "bc", dpU, trace.WithReadModel("bc.dp"))
		if err != nil {
			t.Fatalf("WrapDetachedProjection: %v", err)
		}
		assertParity(t, "DetachedProjection/"+tc.name,
			func() error { return dpU.Handle(context.Background(), pe) },
			func() error { return dpW.Handle(context.Background(), pe) },
			tc.err, tc.panicVal,
		)

		dbpU := &parityDetBatchProj{name: "dbp", err: tc.err, panicVal: tc.panicVal}
		dbpW, err := trace.WrapDetachedBatchProjection(rec, "bc", dbpU, trace.WithReadModel("bc.dbp"))
		if err != nil {
			t.Fatalf("WrapDetachedBatchProjection: %v", err)
		}
		assertParity(t, "DetachedBatchProjection/"+tc.name,
			func() error { return dbpU.Handle(context.Background(), batch) },
			func() error { return dbpW.Handle(context.Background(), batch) },
			tc.err, tc.panicVal,
		)
	}

	t.Run("commit vs rollback DB state parity", func(t *testing.T) {
		t.Parallel()

		ev := store.Event{
			EventID:      uuid.New(),
			StreamType:   "Order",
			StreamID:     "ord-tx-parity",
			EventType:    "OrderPlaced",
			EventVersion: 1,
		}
		commitFail := errors.New("serialization failure")

		for _, mode := range []struct {
			name      string
			rollback  bool
			commitErr error
			wantRows  int
			wantNodes int
		}{
			{name: "commit succeeds", wantRows: 1, wantNodes: 1},
			{name: "rollback discards", rollback: true, wantRows: 0, wantNodes: 0},
			{name: "commit fails", commitErr: commitFail, wantRows: 0, wantNodes: 0},
		} {
			t.Run(mode.name, func(t *testing.T) {
				t.Parallel()

				runTx := func(wrapped bool) (rows []store.Event, rawNodes int, txErr error) {
					rec, recErr := choreo.NewRecorder()
					if recErr != nil {
						t.Fatalf("NewRecorder: %v", recErr)
					}
					rawStore := &parityEventStore{}
					var es store.EventStore = rawStore
					rawBeginner := &parityTxBeginner{store: rawStore, commitErr: mode.commitErr}
					beginner := rawBeginner
					var b interface {
						BeginTx(context.Context, pgx.TxOptions) (pgx.Tx, error)
					} = beginner
					if wrapped {
						es = trace.WrapEventStore(rec, "ordering", rawStore)
						b = trace.WrapTxBeginner(rec, rawBeginner)
					}
					tx, err := b.BeginTx(context.Background(), pgx.TxOptions{})
					if err != nil {
						return nil, 0, err
					}
					ctx := choreo.WithTraceState(context.Background(), choreo.TraceState{
						TraceID:       "tr-tx-parity",
						CurrentStepID: "cmd-tx-parity",
					})
					if _, err := es.Append(ctx, tx, store.NoStream(), []store.Event{ev}); err != nil {
						return nil, 0, err
					}
					if mode.rollback {
						txErr = tx.Rollback(context.Background())
					} else {
						txErr = tx.Commit(context.Background())
					}
					return rawStore.commitRows, len(rec.RawNodes()), txErr
				}

				rowsU, _, errU := runTx(false)
				rowsW, nodesW, errW := runTx(true)
				if !errors.Is(errU, mode.commitErr) || !errors.Is(errW, mode.commitErr) {
					t.Fatalf("tx err mismatch: unwrapped=%v wrapped=%v want=%v", errU, errW, mode.commitErr)
				}
				if !reflect.DeepEqual(rowsU, rowsW) {
					t.Fatalf("DB rows mismatch: unwrapped=%+v wrapped=%+v", rowsU, rowsW)
				}
				if len(rowsW) != mode.wantRows || nodesW != mode.wantNodes {
					t.Fatalf("got (rows=%d nodes=%d), want (rows=%d nodes=%d)", len(rowsW), nodesW, mode.wantRows, mode.wantNodes)
				}
			})
		}
	})
}

func TestParity_ExternalWrappers(t *testing.T) {
	t.Parallel()

	boom := errors.New("external adapter failed")
	const wantPanic = "external adapter panic"
	ctx := choreo.WithFlowKey(context.Background(), "external-parity-flow")

	type wrapperCase struct {
		name string
		wrap func(rec *choreo.Recorder, fn func(context.Context) error) error
	}
	wrappers := []wrapperCase{
		{
			name: "RunExternalCall",
			wrap: func(rec *choreo.Recorder, fn func(context.Context) error) error {
				return trace.RunExternalCall(ctx, rec, "payments", "Stripe", fn)
			},
		},
		{
			name: "RunInboundExternal",
			wrap: func(rec *choreo.Recorder, fn func(context.Context) error) error {
				return trace.RunInboundExternal(ctx, rec, "payments", "Stripe", fn)
			},
		},
	}

	type outcomeCase struct {
		name      string
		err       error
		panicVal  any
		wantCalls int
	}
	outcomes := []outcomeCase{
		{name: "success", wantCalls: 1},
		{name: "error identity", err: boom, wantCalls: 1},
		{name: "panic identity", panicVal: wantPanic, wantCalls: 1},
	}

	for _, w := range wrappers {
		t.Run(w.name, func(t *testing.T) {
			t.Parallel()

			for _, oc := range outcomes {
				t.Run(oc.name, func(t *testing.T) {
					t.Parallel()

					var callsU, callsW, callsNil int
					makeFn := func(counter *int) func(context.Context) error {
						return func(context.Context) error {
							*counter++
							if oc.panicVal != nil {
								panic(oc.panicVal)
							}
							return oc.err
						}
					}

					var errU, errW, errNil error
					pU := capturePanic(func() { errU = makeFn(&callsU)(ctx) })
					rec, recErr := choreo.NewRecorder()
					if recErr != nil {
						t.Fatalf("NewRecorder: %v", recErr)
					}
					pW := capturePanic(func() { errW = w.wrap(rec, makeFn(&callsW)) })
					pNil := capturePanic(func() { errNil = w.wrap(nil, makeFn(&callsNil)) })

					if callsU != oc.wantCalls || callsW != oc.wantCalls || callsNil != oc.wantCalls {
						t.Fatalf("calls mismatch: unwrapped=%d wrapped=%d nilRec=%d want=%d",
							callsU, callsW, callsNil, oc.wantCalls)
					}
					if !errors.Is(errU, oc.err) || !errors.Is(errW, oc.err) || !errors.Is(errNil, oc.err) {
						t.Fatalf("err mismatch: unwrapped=%v wrapped=%v nilRec=%v want=%v",
							errU, errW, errNil, oc.err)
					}
					if pU != oc.panicVal || pW != oc.panicVal || pNil != oc.panicVal {
						t.Fatalf("panic mismatch: unwrapped=%v wrapped=%v nilRec=%v want=%v",
							pU, pW, pNil, oc.panicVal)
					}
					if len(rec.RawNodes()) == 0 {
						t.Fatalf("expected recorded spans when recorder is non-nil for %s/%s", w.name, oc.name)
					}
				})
			}
		})
	}
}
