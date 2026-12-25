package trace_test

import (
	"context"
	"slices"
	"testing"
	"uuid"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/choreo/trace"
	"eventsalsa.dev/cqrs"
	"eventsalsa.dev/store"
)

func TestEventStoreWrapper_ForwardsEventsVerbatim(t *testing.T) {
	t.Parallel()

	rec := choreo.NewRecorder()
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
		if n.Kind != choreo.KindEvent || n.TraceID != stateTraceID || n.ParentID != stateStepID {
			t.Fatalf("rawNodes[%d] = %+v, want KindEvent with TraceID=%q ParentID=%q",
				i, n, stateTraceID, stateStepID)
		}
	}
}
