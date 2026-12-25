package trace_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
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
		wrappedB := trace.WrapEventStore(choreo.NewRecorder(), "ordering", rawB)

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
		wrappedB := trace.WrapEventStore(choreo.NewRecorder(), "ordering", rawB)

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
		wrappedB := trace.WrapEventStore(choreo.NewRecorder(), "ordering", rawB)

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

	run := func(t *testing.T, wrapped, withObs, maskRejections bool, handlerErr error, panicVal any) cmdOutcome {
		t.Helper()

		var mws []command.Middleware
		if withObs {
			mws = append(mws, command.ObservabilityMiddleware())
		}
		if wrapped {
			mws = append(mws, trace.CommandMiddleware(choreo.NewRecorder(), "ordering"))
		}
		var opts []command.BusOption
		if len(mws) > 0 {
			opts = append(opts, command.WithMiddleware(mws...))
		}
		if maskRejections {
			opts = append(opts, command.WithMaskRejections())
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
		name           string
		withObs        bool
		maskRejections bool
		handlerErr     error
		panicVal       any
	}{
		{name: "success with obs", withObs: true},
		{name: "success without obs", withObs: false},
		{name: "plain error", withObs: true, handlerErr: domainErr},
		{name: "masked rejection", withObs: true, maskRejections: true, handlerErr: command.Reject(domainErr)},
		{name: "unmasked rejection", withObs: true, maskRejections: false, handlerErr: command.Reject(domainErr)},
		{name: "non-rejection error under maskRejections", withObs: true, maskRejections: true, handlerErr: domainErr},
		{name: "panic propagation", withObs: true, panicVal: "handler boom"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			unwrapped := run(t, false, tc.withObs, tc.maskRejections, tc.handlerErr, tc.panicVal)
			wrapped := run(t, true, tc.withObs, tc.maskRejections, tc.handlerErr, tc.panicVal)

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

	rec := choreo.NewRecorder()

	for _, tc := range []struct {
		name     string
		err      error
		panicVal any
	}{
		{name: "error", err: boom},
		{name: "panic", panicVal: panicMsg},
	} {
		rU := &parityReactor{name: "r", err: tc.err, panicVal: tc.panicVal}
		rW := trace.WrapReactor(rec, "bc", rU)
		assertParity(t, "Reactor/"+tc.name,
			func() error { return rU.React(context.Background(), pe) },
			func() error { return rW.React(context.Background(), pe) },
			tc.err, tc.panicVal,
		)

		trU := &parityTxReactor{name: "tr", err: tc.err, panicVal: tc.panicVal}
		trW := trace.WrapTxReactor(rec, "bc", trU)
		assertParity(t, "TxReactor/"+tc.name,
			func() error { return trU.React(context.Background(), nil, pe) },
			func() error { return trW.React(context.Background(), nil, pe) },
			tc.err, tc.panicVal,
		)

		ipU := &parityTxProj{name: "ip", err: tc.err, panicVal: tc.panicVal}
		ipW := trace.WrapInlineProjection(rec, "bc", "model", ipU)
		assertParity(t, "InlineProjection/"+tc.name,
			func() error { return ipU.Handle(context.Background(), nil, pe) },
			func() error { return ipW.Handle(context.Background(), nil, pe) },
			tc.err, tc.panicVal,
		)

		ibpU := &parityTxBatchProj{name: "ibp", err: tc.err, panicVal: tc.panicVal}
		ibpW := trace.WrapInlineBatchProjection(rec, "bc", "model", ibpU)
		assertParity(t, "InlineBatchProjection/"+tc.name,
			func() error { return ibpU.Handle(context.Background(), nil, batch) },
			func() error { return ibpW.Handle(context.Background(), nil, batch) },
			tc.err, tc.panicVal,
		)

		tpU := &parityTxProj{name: "tp", err: tc.err, panicVal: tc.panicVal}
		tpW := trace.WrapTxProjection(rec, "bc", tpU)
		assertParity(t, "TxProjection/"+tc.name,
			func() error { return tpU.Handle(context.Background(), nil, pe) },
			func() error { return tpW.Handle(context.Background(), nil, pe) },
			tc.err, tc.panicVal,
		)

		dpU := &parityDetProj{name: "dp", err: tc.err, panicVal: tc.panicVal}
		dpW := trace.WrapDetachedProjection(rec, "bc", dpU)
		assertParity(t, "DetachedProjection/"+tc.name,
			func() error { return dpU.Handle(context.Background(), pe) },
			func() error { return dpW.Handle(context.Background(), pe) },
			tc.err, tc.panicVal,
		)

		dbpU := &parityDetBatchProj{name: "dbp", err: tc.err, panicVal: tc.panicVal}
		dbpW := trace.WrapDetachedBatchProjection(rec, "bc", dbpU)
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
					rec := choreo.NewRecorder()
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

func TestParity_HTTPClientAndTransport(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Gateway-Id", "gw-42")
		switch r.URL.Path {
		case "/ok":
			w.WriteHeader(http.StatusOK)
			writeTestBody(t, w, `{"status":"paid"}`)
		case "/422":
			w.WriteHeader(http.StatusUnprocessableEntity)
			writeTestBody(t, w, `{"error":"card_declined"}`)
		case "/502":
			w.WriteHeader(http.StatusBadGateway)
			writeTestBody(t, w, `bad gateway`)
		}
	}))
	t.Cleanup(srv.Close)

	baseClient := srv.Client()
	wrappedClient := trace.WrapHTTPClient(choreo.NewRecorder(), "payments", "Stripe", baseClient)
	ctx := choreo.WithFlowKey(context.Background(), "http-parity-flow")

	for _, tc := range []struct {
		path       string
		wantStatus int
		wantBody   string
	}{
		{path: "/ok", wantStatus: http.StatusOK, wantBody: `{"status":"paid"}`},
		{path: "/422", wantStatus: http.StatusUnprocessableEntity, wantBody: `{"error":"card_declined"}`},
		{path: "/502", wantStatus: http.StatusBadGateway, wantBody: `bad gateway`},
	} {
		t.Run(tc.path, func(t *testing.T) {
			t.Parallel()

			doReq := func(c *http.Client) (int, string, string, error) {
				req, err := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL+tc.path, bytes.NewBufferString(`{}`))
				if err != nil {
					return 0, "", "", err
				}
				resp, err := c.Do(req)
				if err != nil {
					return 0, "", "", err
				}
				defer func() { _ = resp.Body.Close() }()
				body, readErr := io.ReadAll(resp.Body)
				return resp.StatusCode, string(body), resp.Header.Get("X-Gateway-Id"), readErr
			}

			sU, bU, hU, errU := doReq(baseClient)
			sW, bW, hW, errW := doReq(wrappedClient)
			if errU != nil || errW != nil {
				t.Fatalf("unexpected errors: unwrapped=%v wrapped=%v", errU, errW)
			}
			if sU != sW || sW != tc.wantStatus {
				t.Fatalf("status mismatch: unwrapped=%d wrapped=%d want=%d", sU, sW, tc.wantStatus)
			}
			if bU != bW || bW != tc.wantBody {
				t.Fatalf("body mismatch: unwrapped=%q wrapped=%q want=%q", bU, bW, tc.wantBody)
			}
			if hU != hW || hW != "gw-42" {
				t.Fatalf("header mismatch: unwrapped=%q wrapped=%q want=gw-42", hU, hW)
			}
		})
	}

	t.Run("transport error identical", func(t *testing.T) {
		t.Parallel()

		dialErr := errors.New("dial tcp: connection refused")
		baseRT := roundTripFunc(func(*http.Request) (*http.Response, error) {
			return nil, dialErr
		})
		wrappedRT := trace.WrapHTTPTransport(choreo.NewRecorder(), "payments", "Stripe", baseRT)

		req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://stripe.example/charges", http.NoBody)
		if err != nil {
			t.Fatalf("NewRequestWithContext: %v", err)
		}
		respU, errU := baseRT.RoundTrip(req)
		respW, errW := wrappedRT.RoundTrip(req)
		if respU != nil {
			_ = respU.Body.Close()
		}
		if respW != nil {
			_ = respW.Body.Close()
		}
		if respU != nil || respW != nil {
			t.Fatalf("expected nil responses, got unwrapped=%v wrapped=%v", respU, respW)
		}
		if !errors.Is(errU, dialErr) || !errors.Is(errW, dialErr) {
			t.Fatalf("transport error mismatch: unwrapped=%v wrapped=%v want=%v", errU, errW, dialErr)
		}
	})
}
