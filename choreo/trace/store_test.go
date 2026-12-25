package trace_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"uuid"

	"github.com/jackc/pgx/v5"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/choreo/trace"
	"eventsalsa.dev/cqrs"
	"eventsalsa.dev/store"
)

type appendOnlyEventStore struct {
	appended int
}

func (a *appendOnlyEventStore) Append(
	_ context.Context,
	_ pgx.Tx,
	_ store.ExpectedVersion,
	events []store.Event,
) (store.AppendResult, error) {
	a.appended += len(events)
	persisted := make([]store.PersistedEvent, len(events))
	for i := range events {
		ev := &events[i]
		persisted[i] = store.PersistedEvent{
			StreamType:   ev.StreamType,
			StreamID:     ev.StreamID,
			EventID:      ev.EventID,
			EventType:    ev.EventType,
			EventVersion: ev.EventVersion,
			TraceID:      ev.TraceID,
			CausationID:  ev.CausationID,
		}
	}
	return store.AppendResult{Events: persisted}, nil
}

func TestEventStoreWrapper_ForwardsEventsVerbatim(t *testing.T) {
	t.Parallel()

	rec, recErr := choreo.NewRecorder()

	if recErr != nil {

		t.Fatalf("NewRecorder: %v", recErr)

	}
	rawStore := &fakeEventStore{}
	wrappedStore := trace.WrapEventStore(rec, "ordering", rawStore)

	stateTraceID := uuid.New().String()
	stateStepID := uuid.New().String()
	obsTraceID := uuid.New().String()
	obsCmdID := uuid.New().String()
	obsCausationID := uuid.New().String()
	explicitTraceID := uuid.New().String()
	explicitCausationID := uuid.New().String()

	ctx := choreo.WithTraceState(context.Background(), choreo.TraceState{
		TraceID:       stateTraceID,
		CurrentStepID: stateStepID,
		FlowKey:       "verbatim-flow",
	})
	ctx = cqrs.WithObservability(ctx, cqrs.Observability{
		TraceID:     obsTraceID,
		CommandID:   obsCmdID,
		CausationID: obsCausationID,
	})

	input := []store.Event{
		{
			EventID:      uuid.New(),
			StreamType:   "Order",
			StreamID:     "ord-unset",
			EventType:    "OrderPlaced",
			EventVersion: 1,
		},
		{
			EventID:      uuid.New(),
			StreamType:   "Order",
			StreamID:     "ord-empty-valid",
			EventType:    "OrderConfirmed",
			EventVersion: 1,
			TraceID:      store.NullString{String: "", Valid: true},
			CausationID:  store.NullString{String: "", Valid: true},
		},
		{
			EventID:      uuid.New(),
			StreamType:   "Order",
			StreamID:     "ord-explicit",
			EventType:    "OrderShipped",
			EventVersion: 1,
			TraceID:      store.NullString{String: explicitTraceID, Valid: true},
			CausationID:  store.NullString{String: explicitCausationID, Valid: true},
		},
	}
	want := slices.Clone(input)

	res, err := wrappedStore.Append(ctx, nil, store.NoStream(), input)
	if err != nil {
		t.Fatalf("Append: %v", err)
	}
	if len(rawStore.appended) != len(want) {
		t.Fatalf("appended %d events, want %d", len(rawStore.appended), len(want))
	}
	for i := range want {
		if got := rawStore.appended[i]; got.TraceID != want[i].TraceID || got.CausationID != want[i].CausationID {
			t.Fatalf("forwarded event[%d] causal fields = (trace=%+v, cause=%+v), want (trace=%+v, cause=%+v)",
				i, got.TraceID, got.CausationID, want[i].TraceID, want[i].CausationID)
		}
		if got := input[i]; got.TraceID != want[i].TraceID || got.CausationID != want[i].CausationID {
			t.Fatalf("caller input[%d] mutated: (trace=%+v, cause=%+v), want (trace=%+v, cause=%+v)",
				i, got.TraceID, got.CausationID, want[i].TraceID, want[i].CausationID)
		}
		if got := res.Events[i]; got.TraceID != want[i].TraceID || got.CausationID != want[i].CausationID {
			t.Fatalf("persisted event[%d] causal fields = (trace=%+v, cause=%+v), want (trace=%+v, cause=%+v)",
				i, got.TraceID, got.CausationID, want[i].TraceID, want[i].CausationID)
		}
	}

	rawNodes := rec.RawNodes()
	if len(rawNodes) != len(want) {
		t.Fatalf("recorded %d raw nodes, want %d", len(rawNodes), len(want))
	}
	for i, n := range rawNodes {
		if n.Kind != choreo.KindEvent || n.FlowKey != "verbatim-flow" {
			t.Fatalf("rawNodes[%d] = %+v, want KindEvent with FlowKey=%q", i, n, "verbatim-flow")
		}
		if want[i].TraceID.Valid && want[i].TraceID.String != "" {
			if n.TraceID != want[i].TraceID.String {
				t.Fatalf("rawNodes[%d].TraceID = %q, want %q", i, n.TraceID, want[i].TraceID.String)
			}
		} else if n.TraceID == "" || n.TraceID == stateTraceID || n.TraceID == obsTraceID {
			t.Fatalf("rawNodes[%d].TraceID = %q, want freshly minted trace ID distinct from ambient %q and obs %q",
				i, n.TraceID, stateTraceID, obsTraceID)
		}
		wantParent := ""
		if want[i].CausationID.Valid {
			wantParent = want[i].CausationID.String
		}
		if n.ParentID != wantParent {
			t.Fatalf("rawNodes[%d].ParentID = %q, want %q", i, n.ParentID, wantParent)
		}
	}
}

func TestEventStoreWrapper_StrictPersistedTraceAndParent(t *testing.T) {
	t.Parallel()

	rec, recErr := choreo.NewRecorder()

	if recErr != nil {

		t.Fatalf("NewRecorder: %v", recErr)

	}
	wrappedStore := trace.WrapEventStore(rec, "ordering", &fakeEventStore{})

	cmdID := uuid.New().String()
	cmdStepID := "step-cmd-1"
	rec.BindCorrelation("cmd:"+cmdID, cmdStepID)

	ambientCtx := choreo.WithTraceState(context.Background(), choreo.TraceState{
		TraceID:       "ambient-trace",
		CurrentStepID: "ambient-step",
		FlowKey:       "flow-strict",
	})
	ambientCtx = cqrs.WithObservability(ambientCtx, cqrs.Observability{
		TraceID:     "obs-trace",
		CommandID:   cmdID,
		CausationID: "obs-cause",
	})

	evMissing := uuid.New()
	evBlank := uuid.New()
	evMapped := uuid.New()
	evRaw := uuid.New()

	if _, err := wrappedStore.Append(ambientCtx, nil, store.NoStream(), []store.Event{
		{
			EventID:      evMissing,
			StreamType:   "Order",
			StreamID:     "ord-1",
			EventType:    "MissingFields",
			EventVersion: 1,
		},
		{
			EventID:      evBlank,
			StreamType:   "Order",
			StreamID:     "ord-2",
			EventType:    "BlankFields",
			EventVersion: 1,
			TraceID:      store.NullString{String: "   ", Valid: true},
			CausationID:  store.NullString{String: "   ", Valid: true},
		},
		{
			EventID:      evMapped,
			StreamType:   "Order",
			StreamID:     "ord-3",
			EventType:    "MappedCausation",
			EventVersion: 1,
			TraceID:      store.NullString{String: "  persisted-trace  ", Valid: true},
			CausationID:  store.NullString{String: "  " + cmdID + "  ", Valid: true},
		},
		{
			EventID:      evRaw,
			StreamType:   "Order",
			StreamID:     "ord-4",
			EventType:    "RawCausation",
			EventVersion: 1,
			TraceID:      store.NullString{String: "persisted-trace-2", Valid: true},
			CausationID:  store.NullString{String: "unmapped-cause", Valid: true},
		},
	}); err != nil {
		t.Fatalf("Append: %v", err)
	}

	rawNodes := rec.RawNodes()
	if len(rawNodes) != 4 {
		t.Fatalf("recorded %d nodes, want 4", len(rawNodes))
	}

	cases := []struct {
		id         string
		wantTrace  string
		wantParent string
	}{
		{id: evMissing.String(), wantTrace: "", wantParent: ""},
		{id: evBlank.String(), wantTrace: "", wantParent: ""},
		{id: evMapped.String(), wantTrace: "persisted-trace", wantParent: cmdStepID},
		{id: evRaw.String(), wantTrace: "persisted-trace-2", wantParent: "unmapped-cause"},
	}
	for i, tc := range cases {
		n := rawNodes[i]
		if n.ID != tc.id || n.ParentID != tc.wantParent || n.FlowKey != "flow-strict" {
			t.Fatalf("node[%d] = %+v, want id=%q parent=%q flow=flow-strict",
				i, n, tc.id, tc.wantParent)
		}
		if tc.wantTrace != "" {
			if n.TraceID != tc.wantTrace {
				t.Fatalf("node[%d].TraceID = %q, want %q", i, n.TraceID, tc.wantTrace)
			}
		} else if n.TraceID == "" || n.TraceID == "ambient-trace" || n.TraceID == "obs-trace" {
			t.Fatalf("node[%d].TraceID = %q, want freshly minted trace ID distinct from ambient/obs", i, n.TraceID)
		}
		st, ok := rec.LookupTraceState("evt:" + tc.id)
		if !ok || st.TraceID != tc.wantTrace || st.CurrentStepID != tc.id || st.FlowKey != "flow-strict" {
			t.Fatalf("evtKey[%d] = (%+v, %v), want trace=%q step=%q flow=flow-strict",
				i, st, ok, tc.wantTrace, tc.id)
		}
	}
}

func TestWrapEventStore_NilGuardsAndInterfaceParity(t *testing.T) {
	t.Parallel()

	rec, recErr := choreo.NewRecorder()

	if recErr != nil {

		t.Fatalf("NewRecorder: %v", recErr)

	}
	rawWithReader := &fakeEventStore{}
	rawAppendOnly := &appendOnlyEventStore{}

	if got := trace.WrapEventStore(nil, "ordering", rawWithReader); got != rawWithReader {
		t.Fatalf("WrapEventStore(nil, inner) = %T, want inner directly", got)
	}
	if got := trace.WrapEventStore(nil, "ordering", rawAppendOnly); got != rawAppendOnly {
		t.Fatalf("WrapEventStore(nil, appendOnly) = %T, want inner directly", got)
	}
	if got := trace.WrapEventStore(rec, "ordering", nil); got != nil {
		t.Fatalf("WrapEventStore(rec, nil) = %v, want nil", got)
	}
	if got := trace.WrapEventStore(nil, "ordering", nil); got != nil {
		t.Fatalf("WrapEventStore(nil, nil) = %v, want nil", got)
	}

	wrappedWithReader := trace.WrapEventStore(rec, "ordering", rawWithReader)
	if sr, ok := wrappedWithReader.(store.StreamReader); !ok {
		t.Fatalf("expected wrapped store implementing StreamReader when inner does, got %T", wrappedWithReader)
	} else if st, err := sr.ReadStream(context.Background(), nil, "Order", "ord-r", nil, nil); err != nil || st.StreamID != "ord-r" {
		t.Fatalf("ReadStream = (%+v, %v), want StreamID=ord-r", st, err)
	}

	wrappedAppendOnly := trace.WrapEventStore(rec, "ordering", rawAppendOnly)
	if _, ok := wrappedAppendOnly.(store.StreamReader); ok {
		t.Fatalf("expected append-only wrapped store NOT to implement store.StreamReader, got %T", wrappedAppendOnly)
	}
	evID := uuid.New()
	if _, err := wrappedAppendOnly.Append(context.Background(), nil, store.NoStream(), []store.Event{{
		EventID:      evID,
		StreamType:   "Order",
		StreamID:     "ord-ao",
		EventType:    "OrderPlaced",
		EventVersion: 1,
		TraceID:      store.NullString{String: "tr-ao", Valid: true},
	}}); err != nil {
		t.Fatalf("Append append-only: %v", err)
	}
	if rawAppendOnly.appended != 1 || len(rec.RawNodes()) != 1 {
		t.Fatalf("append-only wrapper recorded %d raw nodes and forwarded %d events, want 1 and 1",
			len(rec.RawNodes()), rawAppendOnly.appended)
	}

	wrappedExplicitReader := trace.WrapEventStore(rec, "ordering", rawAppendOnly, trace.WithStreamReader(rawWithReader))
	if sr, ok := wrappedExplicitReader.(store.StreamReader); !ok {
		t.Fatalf("expected StreamReader when WithStreamReader is provided, got %T", wrappedExplicitReader)
	} else if st, err := sr.ReadStream(context.Background(), nil, "Order", "ord-exp", nil, nil); err != nil || st.StreamID != "ord-exp" {
		t.Fatalf("explicit ReadStream = (%+v, %v), want StreamID=ord-exp", st, err)
	}
}

func TestRunEventEmission(t *testing.T) {
	t.Parallel()

	t.Run("success binds evtKey, honors WithEventStepID, and clones metadata", func(t *testing.T) {
		t.Parallel()

		rec, recErr := choreo.NewRecorder()

		if recErr != nil {

			t.Fatalf("NewRecorder: %v", recErr)

		}
		parentCtx := choreo.WithTraceState(context.Background(), choreo.TraceState{
			TraceID:       "tr-run-evt",
			CurrentStepID: "cmd-run-evt",
			FlowKey:       "run-evt-flow",
		})
		meta := map[string]any{"orderId": "ord-1"}
		var insideState choreo.TraceState
		err := trace.RunEventEmission(
			parentCtx,
			rec,
			"ordering",
			"OrderPlaced",
			meta,
			func(stepCtx context.Context) error {
				insideState, _ = choreo.TraceStateFromContext(stepCtx)
				meta["orderId"] = "mutated"
				return nil
			},
			trace.WithEventStepID("  evt-custom-1  "),
		)
		if err != nil {
			t.Fatalf("RunEventEmission: %v", err)
		}

		wantState := choreo.TraceState{
			TraceID:       "tr-run-evt",
			CurrentStepID: "evt-custom-1",
			FlowKey:       "run-evt-flow",
		}
		if insideState != wantState {
			t.Fatalf("insideState = %+v, want %+v", insideState, wantState)
		}
		bound, ok := rec.LookupTraceState("evt:evt-custom-1")
		if !ok || bound != wantState {
			t.Fatalf("evtKey binding = (%+v, %v), want (%+v, true)", bound, ok, wantState)
		}
		nodes := rec.RawNodes()
		if len(nodes) != 1 || nodes[0].ID != "evt-custom-1" || nodes[0].ParentID != "cmd-run-evt" || nodes[0].Outcome != choreo.OutcomeSucceeded {
			t.Fatalf("unexpected raw nodes: %+v", nodes)
		}
		if nodes[0].Metadata["orderId"] != "ord-1" {
			t.Fatalf("expected cloned metadata orderId=ord-1, got %v", nodes[0].Metadata["orderId"])
		}
	})

	t.Run("error does not bind evtKey and records rejected outcome", func(t *testing.T) {
		t.Parallel()

		rec, recErr := choreo.NewRecorder()

		if recErr != nil {

			t.Fatalf("NewRecorder: %v", recErr)

		}
		boom := errors.New("publish failed")
		err := trace.RunEventEmission(
			context.Background(),
			rec,
			"ordering",
			"OrderPlaced",
			nil,
			func(context.Context) error { return boom },
			trace.WithEventStepID("evt-failed-1"),
		)
		if !errors.Is(err, boom) {
			t.Fatalf("err = %v, want %v", err, boom)
		}
		if _, ok := rec.LookupTraceState("evt:evt-failed-1"); ok {
			t.Fatal("evtKey must not be bound when RunEventEmission returns an error")
		}
		nodes := rec.RawNodes()
		if len(nodes) != 1 || nodes[0].Outcome != choreo.OutcomeRejected || nodes[0].Error != boom.Error() {
			t.Fatalf("unexpected raw nodes on error: %+v", nodes)
		}
	})

	t.Run("nil recorder invokes callback directly", func(t *testing.T) {
		t.Parallel()

		called := false
		base := choreo.WithFlowKey(context.Background(), "nil-rec")
		err := trace.RunEventEmission(base, nil, "ordering", "OrderPlaced", nil, func(ctx context.Context) error {
			called = true
			if ctx != base {
				t.Fatal("expected original context passed through when rec is nil")
			}
			return nil
		})
		if err != nil || !called {
			t.Fatalf("err=%v called=%v", err, called)
		}
	})
}
