package trace_test

import (
	"context"
	"errors"
	"runtime"
	"testing"
	"uuid"

	"github.com/jackc/pgx/v5"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/choreo/trace"
	"eventsalsa.dev/store"
)

type fnTxBatchProj struct {
	name string
	fn   func(context.Context, pgx.Tx, []store.PersistedEvent) error
}

func (p *fnTxBatchProj) Name() string { return p.name }
func (p *fnTxBatchProj) Handle(ctx context.Context, tx pgx.Tx, events []store.PersistedEvent) error {
	return p.fn(ctx, tx, events)
}

type fnDetachedBatchProj struct {
	name string
	fn   func(context.Context, []store.PersistedEvent) error
}

func (p *fnDetachedBatchProj) Name() string { return p.name }
func (p *fnDetachedBatchProj) Handle(ctx context.Context, events []store.PersistedEvent) error {
	return p.fn(ctx, events)
}

type fnInlineBatchProj struct {
	name string
	fn   func(context.Context, pgx.Tx, []store.PersistedEvent) error
}

func (p *fnInlineBatchProj) Name() string { return p.name }
func (p *fnInlineBatchProj) Handle(ctx context.Context, tx pgx.Tx, events []store.PersistedEvent) error {
	return p.fn(ctx, tx, events)
}

func sampleBatchEvents(traceID string) []store.PersistedEvent {
	return []store.PersistedEvent{
		{
			EventID:    uuid.New(),
			StreamType: "Order",
			StreamID:   "ord-b-1",
			EventType:  "OrderPlaced",
			TraceID:    store.NullString{String: traceID, Valid: true},
		},
		{
			EventID:    uuid.New(),
			StreamType: "Order",
			StreamID:   "ord-b-2",
			EventType:  "OrderConfirmed",
			TraceID:    store.NullString{String: traceID, Valid: true},
		},
	}
}

func assertBatchRawMetadata(t *testing.T, nodes []choreo.RawNode, events []store.PersistedEvent, wantOutcome choreo.Outcome, wantErr string) {
	t.Helper()
	if len(nodes) != len(events) {
		t.Fatalf("got %d raw nodes, want %d: %+v", len(nodes), len(events), nodes)
	}
	for i := range events {
		ev := &events[i]
		n := nodes[i]
		if n.ParentID != ev.EventID.String() {
			t.Fatalf("node[%d].ParentID = %q, want %q", i, n.ParentID, ev.EventID.String())
		}
		if n.Kind != choreo.KindProjection {
			t.Fatalf("node[%d].Kind = %q, want projection", i, n.Kind)
		}
		if n.Outcome != wantOutcome {
			t.Fatalf("node[%d].Outcome = %q, want %q", i, n.Outcome, wantOutcome)
		}
		if n.Error != wantErr {
			t.Fatalf("node[%d].Error = %q, want %q", i, n.Error, wantErr)
		}
		if n.Metadata["streamType"] != ev.StreamType ||
			n.Metadata["streamID"] != ev.StreamID ||
			n.Metadata["eventType"] != ev.EventType {
			t.Fatalf("node[%d].Metadata = %+v, want streamType=%q streamID=%q eventType=%q",
				i, n.Metadata, ev.StreamType, ev.StreamID, ev.EventType)
		}
	}
}

func TestBatchProjections_OutcomeMetadataAndPanicGoexit(t *testing.T) {
	t.Parallel()

	type batchCase struct {
		name       string
		run        func(rec *choreo.Recorder, tx pgx.Tx, events []store.PersistedEvent, fn func(context.Context, []store.PersistedEvent) error) error
		supportsTx bool
	}

	cases := []batchCase{
		{
			name:       "WrapTxBatchProjection",
			supportsTx: true,
			run: func(rec *choreo.Recorder, tx pgx.Tx, events []store.PersistedEvent, fn func(context.Context, []store.PersistedEvent) error) error {
				h, err := trace.WrapTxBatchProjection(rec, "ordering", &fnTxBatchProj{
					name: "tx_batch_proj",
					fn: func(ctx context.Context, _ pgx.Tx, evs []store.PersistedEvent) error {
						return fn(ctx, evs)
					},
				}, trace.WithReadModel("ordering.tx_batch_rm"))
				if err != nil {
					return err
				}
				return h.Handle(context.Background(), tx, events)
			},
		},
		{
			name:       "WrapDetachedBatchProjection",
			supportsTx: false,
			run: func(rec *choreo.Recorder, _ pgx.Tx, events []store.PersistedEvent, fn func(context.Context, []store.PersistedEvent) error) error {
				h, err := trace.WrapDetachedBatchProjection(rec, "ordering", &fnDetachedBatchProj{
					name: "detached_batch_proj",
					fn:   fn,
				}, trace.WithReadModel("ordering.detached_batch_rm"))
				if err != nil {
					return err
				}
				return h.Handle(context.Background(), events)
			},
		},
		{
			name:       "WrapInlineBatchProjection",
			supportsTx: true,
			run: func(rec *choreo.Recorder, tx pgx.Tx, events []store.PersistedEvent, fn func(context.Context, []store.PersistedEvent) error) error {
				h, err := trace.WrapInlineBatchProjection(rec, "ordering", "ordering.inline_batch_rm", &fnInlineBatchProj{
					name: "inline_batch_proj",
					fn: func(ctx context.Context, _ pgx.Tx, evs []store.PersistedEvent) error {
						return fn(ctx, evs)
					},
				})
				if err != nil {
					return err
				}
				return h.Handle(context.Background(), tx, events)
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			t.Run("success stamps OutcomeSucceeded and per-event metadata", func(t *testing.T) {
				t.Parallel()
				rec, recErr := choreo.NewRecorder()
				if recErr != nil {
					t.Fatalf("NewRecorder: %v", recErr)
				}
				events := sampleBatchEvents(uuid.New().String())
				if err := tc.run(rec, nil, events, func(context.Context, []store.PersistedEvent) error { return nil }); err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				assertBatchRawMetadata(t, rec.RawNodes(), events, choreo.OutcomeSucceeded, "")
			})

			t.Run("error stamps OutcomeRejected and error text on every event", func(t *testing.T) {
				t.Parallel()
				rec, recErr := choreo.NewRecorder()
				if recErr != nil {
					t.Fatalf("NewRecorder: %v", recErr)
				}
				events := sampleBatchEvents(uuid.New().String())
				boom := errors.New("batch write failed")
				err := tc.run(rec, nil, events, func(context.Context, []store.PersistedEvent) error { return boom })
				if !errors.Is(err, boom) {
					t.Fatalf("got err %v, want %v", err, boom)
				}
				assertBatchRawMetadata(t, rec.RawNodes(), events, choreo.OutcomeRejected, boom.Error())
			})

			t.Run("panic records OutcomeRejected on every event and re-panics intact", func(t *testing.T) {
				t.Parallel()
				rec, recErr := choreo.NewRecorder()
				if recErr != nil {
					t.Fatalf("NewRecorder: %v", recErr)
				}
				events := sampleBatchEvents(uuid.New().String())
				gotPanic := capturePanic(func() {
					if err := tc.run(rec, nil, events, func(context.Context, []store.PersistedEvent) error {
						panic("batch boom")
					}); err != nil {
						t.Errorf("unexpected error before panic: %v", err)
					}
				})
				if gotPanic != "batch boom" {
					t.Fatalf("recovered panic = %v, want %q", gotPanic, "batch boom")
				}
				assertBatchRawMetadata(t, rec.RawNodes(), events, choreo.OutcomeRejected, "batch boom")
			})

			t.Run("runtime.Goexit records OutcomeRejected on every event", func(t *testing.T) {
				t.Parallel()
				rec, recErr := choreo.NewRecorder()
				if recErr != nil {
					t.Fatalf("NewRecorder: %v", recErr)
				}
				events := sampleBatchEvents(uuid.New().String())
				done := make(chan struct{})
				go func() {
					defer close(done)
					if err := tc.run(rec, nil, events, func(context.Context, []store.PersistedEvent) error {
						runtime.Goexit()
						return nil
					}); err != nil {
						t.Errorf("unexpected error on Goexit: %v", err)
					}
				}()
				<-done
				assertBatchRawMetadata(t, rec.RawNodes(), events, choreo.OutcomeRejected, "runtime.Goexit")
			})

			t.Run("single-event batch hydrates event causation and multi-event or empty leaves ctx unchanged", func(t *testing.T) {
				t.Parallel()
				rec, recErr := choreo.NewRecorder()
				if recErr != nil {
					t.Fatalf("NewRecorder: %v", recErr)
				}
				traceID := uuid.New().String()
				events := sampleBatchEvents(traceID)
				rec.BindTraceState("evt:"+events[0].EventID.String(), choreo.TraceState{
					TraceID:       traceID,
					CurrentStepID: events[0].EventID.String(),
					FlowKey:       "single-batch-flow",
				})

				var singleState choreo.TraceState
				var singleOK bool
				if err := tc.run(rec, nil, events[:1], func(ctx context.Context, _ []store.PersistedEvent) error {
					singleState, singleOK = choreo.TraceStateFromContext(ctx)
					return nil
				}); err != nil {
					t.Fatalf("single-event batch error: %v", err)
				}
				if !singleOK || singleState.CurrentStepID != events[0].EventID.String() || singleState.TraceID != traceID || singleState.FlowKey != "single-batch-flow" {
					t.Fatalf("single-event hydrated state = (ok=%v, %+v), want event %q", singleOK, singleState, events[0].EventID.String())
				}

				var multiOK bool
				if err := tc.run(rec, nil, events, func(ctx context.Context, _ []store.PersistedEvent) error {
					_, multiOK = choreo.TraceStateFromContext(ctx)
					return nil
				}); err != nil {
					t.Fatalf("multi-event batch error: %v", err)
				}
				if multiOK {
					t.Fatal("multi-event batch must pass ctx unchanged without hydrating a single event's TraceState")
				}

				var emptyOK bool
				if err := tc.run(rec, nil, nil, func(ctx context.Context, _ []store.PersistedEvent) error {
					_, emptyOK = choreo.TraceStateFromContext(ctx)
					return nil
				}); err != nil {
					t.Fatalf("empty batch error: %v", err)
				}
				if emptyOK {
					t.Fatal("empty batch must pass ctx unchanged")
				}
			})

			if tc.supportsTx {
				t.Run("buffered tx defers batch error and panic spans and hydrates single-event from tx buffer", func(t *testing.T) {
					t.Parallel()
					rec, recErr := choreo.NewRecorder()
					if recErr != nil {
						t.Fatalf("NewRecorder: %v", recErr)
					}
					beginner := trace.WrapTxBeginner(rec, &fakeTxBeginner{})
					wrappedStore := trace.WrapEventStore(rec, "ordering", &fakeEventStore{})
					tx, err := beginner.BeginTx(context.Background(), pgx.TxOptions{})
					if err != nil {
						t.Fatalf("BeginTx: %v", err)
					}

					traceID := uuid.New().String()
					appendCtx := choreo.WithTraceState(context.Background(), choreo.TraceState{
						TraceID:       traceID,
						CurrentStepID: "cmd-buf-batch",
						FlowKey:       "buf-batch-flow",
					})
					res, err := wrappedStore.Append(appendCtx, tx, store.NoStream(), []store.Event{
						{EventID: uuid.New(), StreamType: "Order", StreamID: "ord-bb-1", EventType: "OrderPlaced", EventVersion: 1, TraceID: store.NullString{String: traceID, Valid: true}},
						{EventID: uuid.New(), StreamType: "Order", StreamID: "ord-bb-2", EventType: "OrderConfirmed", EventVersion: 1, TraceID: store.NullString{String: traceID, Valid: true}},
					})
					if err != nil {
						t.Fatalf("Append: %v", err)
					}
					events := res.Events

					var gotState choreo.TraceState
					var gotOK bool
					if err := tc.run(rec, tx, events[:1], func(ctx context.Context, _ []store.PersistedEvent) error {
						gotState, gotOK = choreo.TraceStateFromContext(ctx)
						return nil
					}); err != nil {
						t.Fatalf("single buffered batch: %v", err)
					}
					if !gotOK || gotState.CurrentStepID != events[0].EventID.String() || gotState.FlowKey != "buf-batch-flow" {
						t.Fatalf("buffered single-event hydrated state = (ok=%v, %+v)", gotOK, gotState)
					}

					boom := errors.New("buffered batch error")
					if err := tc.run(rec, tx, events, func(context.Context, []store.PersistedEvent) error { return boom }); !errors.Is(err, boom) {
						t.Fatalf("buffered error batch = %v, want %v", err, boom)
					}

					gotPanic := capturePanic(func() {
						if err := tc.run(rec, tx, events, func(context.Context, []store.PersistedEvent) error {
							panic("buffered batch panic")
						}); err != nil {
							t.Errorf("unexpected error before panic: %v", err)
						}
					})
					if gotPanic != "buffered batch panic" {
						t.Fatalf("recovered panic = %v, want buffered batch panic", gotPanic)
					}

					if got := len(rec.RawNodes()); got != 0 {
						t.Fatalf("expected 0 nodes before Commit, got %d", got)
					}
					if err := tx.Commit(context.Background()); err != nil {
						t.Fatalf("Commit: %v", err)
					}

					raw := rec.RawNodes()
					// 2 event nodes + 1 single-event ok + 2 error + 2 panic = 7 nodes.
					if len(raw) != 7 {
						t.Fatalf("got %d raw nodes after Commit, want 7: %+v", len(raw), raw)
					}
					assertBatchRawMetadata(t, raw[2:3], events[:1], choreo.OutcomeSucceeded, "")
					assertBatchRawMetadata(t, raw[3:5], events, choreo.OutcomeRejected, boom.Error())
					assertBatchRawMetadata(t, raw[5:7], events, choreo.OutcomeRejected, "buffered batch panic")
				})
			}
		})
	}
}

func TestRunBufferedStep_GoexitRecordsRuntimeGoexit(t *testing.T) {
	t.Parallel()

	rec, recErr := choreo.NewRecorder()

	if recErr != nil {

		t.Fatalf("NewRecorder: %v", recErr)

	}
	beginner := trace.WrapTxBeginner(rec, &fakeTxBeginner{})
	tx, err := beginner.BeginTx(context.Background(), pgx.TxOptions{})
	if err != nil {
		t.Fatalf("BeginTx: %v", err)
	}

	ev := store.PersistedEvent{
		EventID:    uuid.New(),
		StreamType: "Order",
		StreamID:   "ord-goexit-1",
		EventType:  "OrderPlaced",
		TraceID:    store.NullString{String: uuid.New().String(), Valid: true},
	}
	reactor, err := trace.WrapTxReactor(rec, "ordering", &stubTxReactor{
		name: "goexit_policy",
		fn: func(context.Context, pgx.Tx, store.PersistedEvent) error {
			runtime.Goexit()
			return nil
		},
	})
	if err != nil {
		t.Fatalf("WrapTxReactor: %v", err)
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		if reactErr := reactor.React(context.Background(), tx, ev); reactErr != nil {
			t.Errorf("unexpected error on Goexit: %v", reactErr)
		}
	}()
	<-done

	if got := len(rec.RawNodes()); got != 0 {
		t.Fatalf("expected 0 nodes before Commit, got %d", got)
	}
	if err := tx.Commit(context.Background()); err != nil {
		t.Fatalf("Commit: %v", err)
	}
	raw := rec.RawNodes()
	if len(raw) != 1 {
		t.Fatalf("got %d raw nodes, want 1: %+v", len(raw), raw)
	}
	if raw[0].Outcome != choreo.OutcomeRejected || raw[0].Error != "runtime.Goexit" {
		t.Fatalf("buffered Goexit node = %+v, want outcome=rejected error=runtime.Goexit", raw[0])
	}
}
