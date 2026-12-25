package trace_test

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/choreo/trace"
	"eventsalsa.dev/cqrs/command"
	cqrspostgres "eventsalsa.dev/cqrs/persistence/postgres"
	"eventsalsa.dev/store"
)

type blankTxProj struct{}

func (*blankTxProj) Name() string                                               { return "   " }
func (*blankTxProj) Handle(context.Context, pgx.Tx, store.PersistedEvent) error { return nil }

type blankTxBatchProj struct{}

func (*blankTxBatchProj) Name() string                                                 { return "" }
func (*blankTxBatchProj) Handle(context.Context, pgx.Tx, []store.PersistedEvent) error { return nil }

type blankDetProj struct{}

func (*blankDetProj) Name() string                                       { return " " }
func (*blankDetProj) Handle(context.Context, store.PersistedEvent) error { return nil }

type blankDetBatchProj struct{}

func (*blankDetBatchProj) Name() string                                         { return "" }
func (*blankDetBatchProj) Handle(context.Context, []store.PersistedEvent) error { return nil }

type blankReactor struct{}

func (*blankReactor) Name() string                                      { return "  " }
func (*blankReactor) React(context.Context, store.PersistedEvent) error { return nil }

type blankTxReactor struct{}

func (*blankTxReactor) Name() string                                              { return "" }
func (*blankTxReactor) React(context.Context, pgx.Tx, store.PersistedEvent) error { return nil }

func TestEventEmission_StrictOptionsAndNilRecorderParity(t *testing.T) {
	t.Parallel()

	rec, err := choreo.NewRecorder()
	if err != nil {
		t.Fatalf("NewRecorder: %v", err)
	}
	baseCtx := choreo.WithFlowKey(context.Background(), "strict-evt")
	invalidOpts := []struct {
		name string
		opts []trace.EventEmissionOption
	}{
		{name: "nil option", opts: []trace.EventEmissionOption{nil}},
		{name: "empty step id", opts: []trace.EventEmissionOption{trace.WithEventStepID("")}},
		{name: "whitespace step id", opts: []trace.EventEmissionOption{trace.WithEventStepID("  \t ")}},
		{name: "valid then blank step id", opts: []trace.EventEmissionOption{trace.WithEventStepID("ok"), trace.WithEventStepID(" ")}},
	}

	for _, tc := range invalidOpts {
		t.Run("reject/"+tc.name, func(t *testing.T) {
			t.Parallel()

			if _, err := trace.RecordEventEmission(baseCtx, rec, "ordering", "Evt", nil, tc.opts...); err == nil {
				t.Fatal("RecordEventEmission(rec): expected error")
			}
			if _, err := trace.RecordEventEmission(baseCtx, nil, "ordering", "Evt", nil, tc.opts...); err == nil {
				t.Fatal("RecordEventEmission(nil rec): expected error")
			}

			buf := trace.NewTxBuffer(rec, "ordering")
			if _, err := buf.RecordEventEmission(baseCtx, "Evt", nil, tc.opts...); err == nil {
				t.Fatal("TxBuffer.RecordEventEmission(rec): expected error")
			}
			var nilBuf *trace.TxBuffer
			if _, err := nilBuf.RecordEventEmission(baseCtx, "Evt", nil, tc.opts...); err == nil {
				t.Fatal("nil TxBuffer.RecordEventEmission: expected error")
			}
			emptyBuf := trace.NewTxBuffer(nil, "ordering")
			if _, err := emptyBuf.RecordEventEmission(baseCtx, "Evt", nil, tc.opts...); err == nil {
				t.Fatal("TxBuffer(nil rec).RecordEventEmission: expected error")
			}

			called := false
			fn := func(context.Context) error { called = true; return nil }
			if err := trace.RunEventEmission(baseCtx, rec, "ordering", "Evt", nil, fn, tc.opts...); err == nil || called {
				t.Fatalf("RunEventEmission(rec): got err=%v called=%v, want error and not called", err, called)
			}
			if err := trace.RunEventEmission(baseCtx, nil, "ordering", "Evt", nil, fn, tc.opts...); err == nil || called {
				t.Fatalf("RunEventEmission(nil rec): got err=%v called=%v, want error and not called", err, called)
			}
		})
	}

	t.Run("nil recorder with valid option passes through", func(t *testing.T) {
		t.Parallel()
		called := false
		if err := trace.RunEventEmission(baseCtx, nil, "ordering", "Evt", nil, func(ctx context.Context) error {
			called = true
			if ctx != baseCtx {
				t.Fatal("expected baseCtx passed through")
			}
			return nil
		}, trace.WithEventStepID("valid-id")); err != nil || !called {
			t.Fatalf("RunEventEmission(nil rec, valid): err=%v called=%v", err, called)
		}
	})
}

func TestCommandMiddleware_StrictOptionsAndNilRecorderParity(t *testing.T) {
	t.Parallel()

	rec, err := choreo.NewRecorder()
	if err != nil {
		t.Fatalf("NewRecorder: %v", err)
	}

	if _, err := trace.RoutedCommandMiddleware(rec, nil); err == nil {
		t.Fatal("expected error for nil resolveBC")
	}
	if _, err := trace.RoutedCommandMiddleware(nil, nil); err == nil {
		t.Fatal("expected error for nil resolveBC even with nil recorder")
	}

	invalidOpts := []struct {
		name string
		opts []trace.CommandOption
	}{
		{name: "nil option", opts: []trace.CommandOption{nil}},
		{name: "nil command namer", opts: []trace.CommandOption{trace.WithCommandNamer(nil)}},
		{name: "nil actor extractor", opts: []trace.CommandOption{trace.WithActorExtractor(nil)}},
	}
	for _, tc := range invalidOpts {
		t.Run("reject/"+tc.name, func(t *testing.T) {
			t.Parallel()
			if _, err := trace.CommandMiddleware(rec, "ordering", tc.opts...); err == nil {
				t.Fatalf("CommandMiddleware(rec, %s): expected error", tc.name)
			}
			if _, err := trace.CommandMiddleware(nil, "ordering", tc.opts...); err == nil {
				t.Fatalf("CommandMiddleware(nil rec, %s): expected error", tc.name)
			}
			if _, err := trace.RoutedCommandMiddleware(rec, func(any) string { return "ordering" }, tc.opts...); err == nil {
				t.Fatalf("RoutedCommandMiddleware(rec, %s): expected error", tc.name)
			}
			if _, err := trace.RoutedCommandMiddleware(nil, func(any) string { return "ordering" }, tc.opts...); err == nil {
				t.Fatalf("RoutedCommandMiddleware(nil rec, %s): expected error", tc.name)
			}
		})
	}

	t.Run("valid options with nil recorder returns passthrough", func(t *testing.T) {
		t.Parallel()
		mw, err := trace.CommandMiddleware(nil, "ordering",
			trace.WithCommandNamer(func(any) string { return "Custom" }),
			trace.WithActorExtractor(func(context.Context) string { return "Admin" }),
		)
		if err != nil {
			t.Fatalf("CommandMiddleware(nil rec, valid): %v", err)
		}
		called := false
		next := command.UntypedFunc(func(context.Context, any) error { called = true; return nil })
		if err := mw(next)(context.Background(), struct{}{}); err != nil || !called {
			t.Fatalf("passthrough middleware: err=%v called=%v", err, called)
		}
	})
}

func TestConsumerAndInlineWrappers_StrictValidation(t *testing.T) {
	t.Parallel()

	rec, err := choreo.NewRecorder()
	if err != nil {
		t.Fatalf("NewRecorder: %v", err)
	}

	t.Run("invalid ConsumerOption rejected everywhere", func(t *testing.T) {
		t.Parallel()
		badOpts := []struct {
			name string
			opt  trace.ConsumerOption
		}{
			{name: "nil opt", opt: nil},
			{name: "blank projection name", opt: trace.WithProjectionName("   ")},
			{name: "blank readModel", opt: trace.WithReadModel("")},
			{name: "blank operation", opt: trace.WithOperation("\t")},
			{name: "blank policy name", opt: trace.WithPolicyName(" ")},
		}
		for _, tc := range badOpts {
			if _, err := trace.WrapTxProjection(rec, "bc", &stubTxProj{}, trace.WithReadModel("bc.rm"), tc.opt); err == nil {
				t.Errorf("WrapTxProjection accepted %s", tc.name)
			}
			if _, err := trace.WrapTxProjection(nil, "bc", &stubTxProj{}, trace.WithReadModel("bc.rm"), tc.opt); err == nil {
				t.Errorf("WrapTxProjection(nil rec) accepted %s", tc.name)
			}
			if _, err := trace.WrapReactor(rec, "bc", &namedStubReactor{name: "Pol"}, tc.opt); err == nil {
				t.Errorf("WrapReactor accepted %s", tc.name)
			}
			if _, err := trace.WrapInlineProjection(rec, "bc", "bc.rm", &fakeInlineProj{}, tc.opt); err == nil {
				t.Errorf("WrapInlineProjection accepted %s", tc.name)
			}
		}
	})

	t.Run("async projections require non-nil handler, name, and explicit WithReadModel", func(t *testing.T) {
		t.Parallel()

		var typedNilTx *stubTxProj
		var typedNilTxB *stubTxB
		var typedNilDet *stubDet
		var typedNilDetB *stubDetB

		if _, err := trace.WrapTxProjection(rec, "bc", nil, trace.WithReadModel("bc.rm")); err == nil {
			t.Error("expected error for nil TxProjection")
		}
		if _, err := trace.WrapTxProjection(nil, "bc", typedNilTx, trace.WithReadModel("bc.rm")); err == nil {
			t.Error("expected error for typed-nil TxProjection with nil recorder")
		}
		if _, err := trace.WrapTxProjection(rec, "bc", &stubTxProj{}); err == nil {
			t.Error("expected error for TxProjection missing WithReadModel")
		}
		if _, err := trace.WrapTxProjection(rec, "bc", &blankTxProj{}, trace.WithReadModel("bc.rm")); err == nil {
			t.Error("expected error for blank TxProjection.Name without WithProjectionName")
		}
		if _, err := trace.WrapTxProjection(rec, "bc", &blankTxProj{}, trace.WithProjectionName("p"), trace.WithReadModel("bc.rm")); err != nil {
			t.Errorf("expected explicit WithProjectionName to satisfy blank Name(): %v", err)
		}

		if _, err := trace.WrapTxBatchProjection(rec, "bc", typedNilTxB, trace.WithReadModel("bc.rm")); err == nil {
			t.Error("expected error for typed-nil TxBatchProjection")
		}
		if _, err := trace.WrapTxBatchProjection(rec, "bc", &stubTxB{}); err == nil {
			t.Error("expected error for TxBatchProjection missing WithReadModel")
		}
		if _, err := trace.WrapTxBatchProjection(rec, "bc", &blankTxBatchProj{}, trace.WithReadModel("bc.rm")); err == nil {
			t.Error("expected error for blank TxBatchProjection.Name")
		}

		if _, err := trace.WrapDetachedProjection(rec, "bc", typedNilDet, trace.WithReadModel("bc.rm")); err == nil {
			t.Error("expected error for typed-nil DetachedProjection")
		}
		if _, err := trace.WrapDetachedProjection(rec, "bc", &stubDet{}); err == nil {
			t.Error("expected error for DetachedProjection missing WithReadModel")
		}
		if _, err := trace.WrapDetachedProjection(rec, "bc", &blankDetProj{}, trace.WithReadModel("bc.rm")); err == nil {
			t.Error("expected error for blank DetachedProjection.Name")
		}

		if _, err := trace.WrapDetachedBatchProjection(rec, "bc", typedNilDetB, trace.WithReadModel("bc.rm")); err == nil {
			t.Error("expected error for typed-nil DetachedBatchProjection")
		}
		if _, err := trace.WrapDetachedBatchProjection(rec, "bc", &stubDetB{}); err == nil {
			t.Error("expected error for DetachedBatchProjection missing WithReadModel")
		}
		if _, err := trace.WrapDetachedBatchProjection(rec, "bc", &blankDetBatchProj{}, trace.WithReadModel("bc.rm")); err == nil {
			t.Error("expected error for blank DetachedBatchProjection.Name")
		}

		// Valid nil-recorder passthrough
		txH := &stubTxProj{}
		if got, err := trace.WrapTxProjection(nil, "bc", txH, trace.WithReadModel("bc.rm")); err != nil || got != txH {
			t.Errorf("WrapTxProjection(nil rec, valid) = (%v, %v), want (txH, nil)", got, err)
		}
		txBH := &stubTxB{}
		if got, err := trace.WrapTxBatchProjection(nil, "bc", txBH, trace.WithReadModel("bc.rm")); err != nil || got != txBH {
			t.Errorf("WrapTxBatchProjection(nil rec, valid) = (%v, %v), want (txBH, nil)", got, err)
		}
		detH := &stubDet{}
		if got, err := trace.WrapDetachedProjection(nil, "bc", detH, trace.WithReadModel("bc.rm")); err != nil || got != detH {
			t.Errorf("WrapDetachedProjection(nil rec, valid) = (%v, %v), want (detH, nil)", got, err)
		}
		detBH := &stubDetB{}
		if got, err := trace.WrapDetachedBatchProjection(nil, "bc", detBH, trace.WithReadModel("bc.rm")); err != nil || got != detBH {
			t.Errorf("WrapDetachedBatchProjection(nil rec, valid) = (%v, %v), want (detBH, nil)", got, err)
		}
	})

	t.Run("reactors require non-nil handler and policy name unless relay", func(t *testing.T) {
		t.Parallel()

		var typedNilR *namedStubReactor
		var typedNilTxR *stubTxReactor

		if _, err := trace.WrapReactor(rec, "bc", nil); err == nil {
			t.Error("expected error for nil Reactor")
		}
		if _, err := trace.WrapReactor(nil, "bc", typedNilR); err == nil {
			t.Error("expected error for typed-nil Reactor with nil recorder")
		}
		if _, err := trace.WrapReactor(rec, "bc", &blankReactor{}); err == nil {
			t.Error("expected error for blank Reactor.Name without WithPolicyName")
		}
		if _, err := trace.WrapReactor(rec, "bc", &blankReactor{}, trace.WithPolicyName("MyPolicy")); err != nil {
			t.Errorf("expected WithPolicyName to satisfy blank Name(): %v", err)
		}
		if _, err := trace.WrapReactor(rec, "bc", &blankReactor{}, trace.WithReactorAsRelay()); err != nil {
			t.Errorf("expected relay reactor to allow blank Name(): %v", err)
		}

		if _, err := trace.WrapTxReactor(rec, "bc", nil); err == nil {
			t.Error("expected error for nil TxReactor")
		}
		if _, err := trace.WrapTxReactor(nil, "bc", typedNilTxR); err == nil {
			t.Error("expected error for typed-nil TxReactor with nil recorder")
		}
		if _, err := trace.WrapTxReactor(rec, "bc", &blankTxReactor{}); err == nil {
			t.Error("expected error for blank TxReactor.Name without WithPolicyName")
		}
		if _, err := trace.WrapTxReactor(rec, "bc", &blankTxReactor{}, trace.WithPolicyName("MyTxPolicy")); err != nil {
			t.Errorf("expected WithPolicyName to satisfy blank TxReactor.Name(): %v", err)
		}
		if _, err := trace.WrapTxReactor(rec, "bc", &blankTxReactor{}, trace.WithReactorAsRelay()); err != nil {
			t.Errorf("expected relay TxReactor to allow blank Name(): %v", err)
		}

		validR := &namedStubReactor{name: "Pol"}
		if got, err := trace.WrapReactor(nil, "bc", validR); err != nil || got != validR {
			t.Errorf("WrapReactor(nil rec, valid) = (%v, %v), want (validR, nil)", got, err)
		}
		validTxR := &stubTxReactor{name: "TxPol"}
		if got, err := trace.WrapTxReactor(nil, "bc", validTxR); err != nil || got != validTxR {
			t.Errorf("WrapTxReactor(nil rec, valid) = (%v, %v), want (validTxR, nil)", got, err)
		}
	})

	t.Run("inline projections require non-nil handler, explicit name, and readModel", func(t *testing.T) {
		t.Parallel()

		var typedNilInline *fakeInlineProj
		var typedNilInlineBatch *fakeInlineBatchProj
		var nilFunc cqrspostgres.ProjectionFunc
		var nilBatchFunc cqrspostgres.BatchProjectionFunc

		fn := cqrspostgres.ProjectionFunc(func(context.Context, pgx.Tx, store.PersistedEvent) error { return nil })
		bfn := cqrspostgres.BatchProjectionFunc(func(context.Context, pgx.Tx, []store.PersistedEvent) error { return nil })

		if _, err := trace.WrapInlineProjection(rec, "bc", "bc.rm", typedNilInline); err == nil {
			t.Error("expected error for typed-nil inline projection")
		}
		if _, err := trace.WrapInlineProjection(nil, "bc", "bc.rm", nilFunc, trace.WithProjectionName("p")); err == nil {
			t.Error("expected error for typed-nil ProjectionFunc with nil recorder")
		}
		if _, err := trace.WrapInlineProjection(rec, "bc", "bc.rm", fn); err == nil {
			t.Error("expected error for ProjectionFunc missing WithProjectionName")
		}
		if _, err := trace.WrapInlineProjection(rec, "bc", "   ", fn, trace.WithProjectionName("p")); err == nil {
			t.Error("expected error for blank readModel without WithReadModel")
		}
		if _, err := trace.WrapInlineProjection(rec, "bc", "bc.rm", fn, trace.WithProjectionName("p")); err != nil {
			t.Errorf("expected valid ProjectionFunc with WithProjectionName: %v", err)
		}

		if _, err := trace.WrapInlineBatchProjection(rec, "bc", "bc.rm", typedNilInlineBatch); err == nil {
			t.Error("expected error for typed-nil inline batch projection")
		}
		if _, err := trace.WrapInlineBatchProjection(nil, "bc", "bc.rm", nilBatchFunc, trace.WithProjectionName("bp")); err == nil {
			t.Error("expected error for typed-nil BatchProjectionFunc with nil recorder")
		}
		if _, err := trace.WrapInlineBatchProjection(rec, "bc", "bc.rm", bfn); err == nil {
			t.Error("expected error for BatchProjectionFunc missing WithProjectionName")
		}
		if _, err := trace.WrapInlineBatchProjection(rec, "bc", "", bfn, trace.WithProjectionName("bp")); err == nil {
			t.Error("expected error for blank batch readModel without WithReadModel")
		}
		if _, err := trace.WrapInlineBatchProjection(rec, "bc", "bc.rm", bfn, trace.WithProjectionName("bp")); err != nil {
			t.Errorf("expected valid BatchProjectionFunc with WithProjectionName: %v", err)
		}
	})
}
