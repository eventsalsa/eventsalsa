package trace_test

import (
	"context"
	"errors"
	"testing"
	"uuid"

	"github.com/jackc/pgx/v5"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/choreo/trace"
	"eventsalsa.dev/consumer"
	"eventsalsa.dev/cqrs/messaging"
	"eventsalsa.dev/store"
)

type stubTxReactor struct {
	fn   func(context.Context, pgx.Tx, store.PersistedEvent) error
	name string
}

func (s *stubTxReactor) Name() string {
	if s.name != "" {
		return s.name
	}
	return "order_cmd_outbox_policy"
}

//nolint:gocritic // interface method signature requires value store.PersistedEvent
func (s *stubTxReactor) React(ctx context.Context, tx pgx.Tx, ev store.PersistedEvent) error {
	return s.fn(ctx, tx, ev)
}

func TestWrapTxReactor_HappyPathAndPolicyName(t *testing.T) {
	t.Parallel()

	rec, recErr := choreo.NewRecorder()

	if recErr != nil {

		t.Fatalf("NewRecorder: %v", recErr)

	}
	eventID := uuid.New()
	traceID := uuid.New().String()

	flowCtx := choreo.WithFlowKey(context.Background(), "tx-reactor-happy")
	rec.BoundedContext("ordering").RecordStep(flowCtx, &choreo.Step{
		StepID:  eventID.String(),
		Kind:    choreo.KindEvent,
		Name:    "OrderPlaced",
		FlowKey: "tx-reactor-happy",
	})
	rec.BindTraceState("evt:"+eventID.String(), choreo.TraceState{
		TraceID:       traceID,
		CurrentStepID: eventID.String(),
		FlowKey:       "tx-reactor-happy",
	})

	pe := store.PersistedEvent{
		StreamType:   "Order",
		StreamID:     "ord-101",
		EventID:      eventID,
		EventType:    "OrderPlaced",
		EventVersion: 1,
		TraceID:      store.NullString{String: traceID, Valid: true},
	}

	var gotState choreo.TraceState
	var gotOK bool
	wrapped, err := trace.WrapTxReactor(rec, "ordering", &stubTxReactor{
		fn: func(ctx context.Context, _ pgx.Tx, ev store.PersistedEvent) error {
			gotState, gotOK = choreo.TraceStateFromContext(ctx)
			if ev.StreamID != "ord-101" {
				return errors.New("unexpected stream id")
			}
			return nil
		},
	}, trace.WithPolicyName("DispatchOrderFollowUps"))
	if err != nil {
		t.Fatalf("WrapTxReactor: %v", err)
	}

	reg := consumer.NewRegistry()
	if err := reg.Add(wrapped); err != nil {
		t.Fatalf("Registry.Add(wrapped TxReactor) failed: %v", err)
	}
	if err := wrapped.React(context.Background(), nil, pe); err != nil {
		t.Fatalf("wrapped.React failed: %v", err)
	}
	if !gotOK || gotState.TraceID != traceID || gotState.FlowKey != "tx-reactor-happy" {
		t.Fatalf("unexpected trace state inside TxReactor: ok=%v state=%+v", gotOK, gotState)
	}

	snap, err := rec.Compile()
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	var eventNodeID string
	var foundPolicy bool
	for i := range snap.Nodes {
		n := snap.Nodes[i]
		if n.Kind == choreo.KindEvent && n.Name == "OrderPlaced" {
			eventNodeID = n.ID
		}
	}
	for i := range snap.Nodes {
		n := snap.Nodes[i]
		if n.Kind == choreo.KindPolicy && n.Name == "DispatchOrderFollowUps" {
			foundPolicy = true
			if n.ParentID != eventNodeID {
				t.Fatalf("policy ParentID = %q, want %q", n.ParentID, eventNodeID)
			}
			if n.Outcome != choreo.OutcomeSucceeded {
				t.Fatalf("policy Outcome = %q, want %q", n.Outcome, choreo.OutcomeSucceeded)
			}
		}
	}
	if !foundPolicy {
		t.Fatalf("expected KindPolicy node DispatchOrderFollowUps, got %+v", snap.Nodes)
	}
}

func TestWrapTxReactor_ErrorPropagationAndTxBuffer(t *testing.T) {
	t.Parallel()

	t.Run("error propagates without losing policy trace", func(t *testing.T) {
		t.Parallel()

		rec, recErr := choreo.NewRecorder()

		if recErr != nil {

			t.Fatalf("NewRecorder: %v", recErr)

		}
		eventID := uuid.New()
		traceID := uuid.New().String()
		boom := errors.New("outbox insert failed")

		rec.BoundedContext("ordering").RecordStep(choreo.WithFlowKey(context.Background(), "tx-reactor-err"), &choreo.Step{
			StepID:  eventID.String(),
			Kind:    choreo.KindEvent,
			Name:    "OrderPlaced",
			FlowKey: "tx-reactor-err",
		})

		pe := store.PersistedEvent{
			StreamType: "Order",
			StreamID:   "ord-err",
			EventID:    eventID,
			EventType:  "OrderPlaced",
			TraceID:    store.NullString{String: traceID, Valid: true},
		}

		wrapped, err := trace.WrapTxReactor(rec, "ordering", &stubTxReactor{
			fn: func(ctx context.Context, _ pgx.Tx, _ store.PersistedEvent) error {
				buf := trace.NewTxBuffer(rec, "ordering")
				if _, emitErr := buf.RecordEventEmission(ctx, "CmdQueued", nil, trace.WithEventStepID("evt-discarded")); emitErr != nil {
					return emitErr
				}
				buf.Discard()
				return boom
			},
		})
		if err != nil {
			t.Fatalf("WrapTxReactor: %v", err)
		}

		err = wrapped.React(context.Background(), nil, pe)
		if !errors.Is(err, boom) {
			t.Fatalf("got err %v, want %v", err, boom)
		}

		snap, compileErr := rec.Compile()
		if compileErr != nil {
			t.Fatalf("Compile: %v", compileErr)
		}
		var eventNodeID string
		var foundPolicy bool
		for i := range snap.Nodes {
			if snap.Nodes[i].Kind == choreo.KindEvent && snap.Nodes[i].Name == "OrderPlaced" {
				eventNodeID = snap.Nodes[i].ID
			}
		}
		for i := range snap.Nodes {
			n := snap.Nodes[i]
			if n.Name == "CmdQueued" {
				t.Fatalf("discarded TxBuffer span leaked into trace: %+v", n)
			}
			if n.Kind == choreo.KindPolicy && n.Name == "order_cmd_outbox_policy" {
				foundPolicy = true
				if n.ParentID != eventNodeID {
					t.Fatalf("policy ParentID = %q, want %q", n.ParentID, eventNodeID)
				}
				if n.Outcome != choreo.OutcomeRejected {
					t.Fatalf("policy Outcome = %q, want %q", n.Outcome, choreo.OutcomeRejected)
				}
				if n.Error != boom.Error() {
					t.Fatalf("policy Error = %q, want %q", n.Error, boom.Error())
				}
			}
		}
		if !foundPolicy {
			t.Fatalf("expected recorded policy error node, got %+v", snap.Nodes)
		}
	})

	t.Run("TxBuffer commit records deferred event under policy step", func(t *testing.T) {
		t.Parallel()

		rec, recErr := choreo.NewRecorder()

		if recErr != nil {

			t.Fatalf("NewRecorder: %v", recErr)

		}
		eventID := uuid.New()
		rec.BoundedContext("ordering").RecordStep(choreo.WithFlowKey(context.Background(), "tx-buffer-ok"), &choreo.Step{
			StepID:  eventID.String(),
			Kind:    choreo.KindEvent,
			Name:    "OrderPlaced",
			FlowKey: "tx-buffer-ok",
		})
		pe := store.PersistedEvent{
			StreamType: "Order",
			StreamID:   "ord-buf-ok",
			EventID:    eventID,
			EventType:  "OrderPlaced",
		}

		wrapped, err := trace.WrapTxReactor(rec, "ordering", &stubTxReactor{
			fn: func(ctx context.Context, _ pgx.Tx, _ store.PersistedEvent) error {
				buf := trace.NewTxBuffer(rec, "ordering")
				if _, emitErr := buf.RecordEventEmission(ctx, "OutboxCommandQueued", nil, trace.WithEventStepID("evt-committed-1")); emitErr != nil {
					return emitErr
				}
				buf.Commit()
				return nil
			},
		})
		if err != nil {
			t.Fatalf("WrapTxReactor: %v", err)
		}

		if err := wrapped.React(context.Background(), nil, pe); err != nil {
			t.Fatalf("wrapped.React failed: %v", err)
		}

		snap, err := rec.Compile()
		if err != nil {
			t.Fatalf("Compile: %v", err)
		}
		var foundPolicyID string
		var foundEmitted bool
		for i := range snap.Nodes {
			if snap.Nodes[i].Kind == choreo.KindPolicy {
				foundPolicyID = snap.Nodes[i].ID
			}
		}
		for i := range snap.Nodes {
			if snap.Nodes[i].Kind == choreo.KindEvent && snap.Nodes[i].Name == "OutboxCommandQueued" {
				foundEmitted = true
				if snap.Nodes[i].ParentID != foundPolicyID {
					t.Fatalf("emitted ParentID = %q, want policy step %q", snap.Nodes[i].ParentID, foundPolicyID)
				}
			}
		}
		if !foundEmitted {
			t.Fatalf("expected committed TxBuffer event node, got %+v", snap.Nodes)
		}
	})
}

func TestWrapTxReactor_RelayAndNilSafety(t *testing.T) {
	t.Parallel()

	rec, recErr := choreo.NewRecorder()

	if recErr != nil {

		t.Fatalf("NewRecorder: %v", recErr)

	}
	inner := &stubTxReactor{
		fn: func(ctx context.Context, _ pgx.Tx, _ store.PersistedEvent) error {
			if _, ok := choreo.TraceStateFromContext(ctx); !ok {
				return errors.New("expected trace state forwarded in relay mode")
			}
			return nil
		},
	}

	if got, err := trace.WrapTxReactor(nil, "ordering", inner); err != nil || got != inner {
		t.Fatalf("WrapTxReactor(nil, inner) = (%v, %v), want (inner, nil)", got, err)
	}
	if got, err := trace.WrapTxReactor(rec, "ordering", nil); err == nil || got != nil {
		t.Fatalf("WrapTxReactor(rec, nil) = (%v, %v), want (nil, error)", got, err)
	}

	eventID := uuid.New()
	traceID := uuid.New().String()
	relay, err := trace.WrapTxReactor(rec, "ordering", inner, trace.WithReactorAsRelay())
	if err != nil {
		t.Fatalf("WrapTxReactor relay: %v", err)
	}
	pe := store.PersistedEvent{
		StreamType: "Order",
		StreamID:   "ord-relay",
		EventID:    eventID,
		EventType:  "OrderPlaced",
		TraceID:    store.NullString{String: traceID, Valid: true},
	}
	if err := relay.React(context.Background(), nil, pe); err != nil {
		t.Fatalf("relay.React failed: %v", err)
	}
	snap, err := rec.Compile()
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	if len(snap.Nodes) != 0 {
		t.Fatalf("expected zero KindPolicy nodes in relay mode, got %+v", snap.Nodes)
	}
}

func TestForMessageMetadata(t *testing.T) {
	t.Parallel()

	t.Run("nil and empty metadata preserve context", func(t *testing.T) {
		t.Parallel()

		base := choreo.WithFlowKey(context.Background(), "base-flow")
		if got := trace.ForMessageMetadata(base, nil, nil); got != base {
			t.Fatalf("expected unchanged ctx for nil metadata")
		}
		if got := trace.ForMessageMetadata(base, nil, map[string]string{}); got != base {
			t.Fatalf("expected unchanged ctx for empty metadata")
		}
	})

	t.Run("rehydrates saved event trace state from messaging headers", func(t *testing.T) {
		t.Parallel()

		rec, recErr := choreo.NewRecorder()

		if recErr != nil {

			t.Fatalf("NewRecorder: %v", recErr)

		}
		eventID := uuid.New().String()
		traceID := uuid.New().String()
		rec.BindTraceState("evt:"+eventID, choreo.TraceState{
			TraceID:       traceID,
			CurrentStepID: eventID,
			FlowKey:       "contract-flow",
		})

		meta := map[string]string{
			messaging.MetaKind:        string(messaging.KindEvent),
			messaging.MetaScope:       string(messaging.ScopeContract),
			messaging.MetaType:        "OrderPlaced",
			messaging.MetaBC:          "ordering",
			messaging.MetaContentType: string(messaging.ContentTypeJSON),
			messaging.MetaEventID:     eventID,
			messaging.MetaTraceID:     traceID,
			messaging.MetaEncryption:  string(messaging.EncryptionNone),
		}
		if _, err := messaging.ParseFromMap(meta); err != nil {
			t.Fatalf("ParseFromMap: %v", err)
		}

		st, ok := choreo.TraceStateFromContext(trace.ForMessageMetadata(context.Background(), rec, meta))
		if !ok {
			t.Fatal("expected trace state on ctx")
		}
		if st.TraceID != traceID || st.CurrentStepID != eventID || st.FlowKey != "contract-flow" {
			t.Fatalf("unexpected trace state: %+v", st)
		}
	})

	t.Run("resolves causation id without rescuing missing wire trace id", func(t *testing.T) {
		t.Parallel()

		rec, recErr := choreo.NewRecorder()

		if recErr != nil {

			t.Fatalf("NewRecorder: %v", recErr)

		}
		cmdID := uuid.New().String()
		rec.BindTraceState("cmd:"+cmdID, choreo.TraceState{
			TraceID:       "trace-from-cmd",
			CurrentStepID: "step-cmd-1",
			FlowKey:       "cmd-flow",
		})

		st, ok := choreo.TraceStateFromContext(trace.ForMessageMetadata(context.Background(), rec, map[string]string{
			messaging.MetaCausationID: cmdID,
		}))
		if !ok {
			t.Fatal("expected trace state from cmd causation lookup")
		}
		if st.TraceID != "" || st.CurrentStepID != "step-cmd-1" || st.FlowKey != "cmd-flow" {
			t.Fatalf("unexpected cmd-linked state: %+v", st)
		}

		stWithWire, ok := choreo.TraceStateFromContext(trace.ForMessageMetadata(context.Background(), rec, map[string]string{
			messaging.MetaTraceID:     "  wire-trace  ",
			messaging.MetaCausationID: cmdID,
		}))
		if !ok || stWithWire.TraceID != "wire-trace" || stWithWire.CurrentStepID != "step-cmd-1" || stWithWire.FlowKey != "cmd-flow" {
			t.Fatalf("unexpected wire-trace cmd-linked state: ok=%v state=%+v", ok, stWithWire)
		}

		rawSt, rawOK := choreo.TraceStateFromContext(trace.ForMessageMetadata(context.Background(), nil, map[string]string{
			messaging.MetaTraceID:     "raw-trace",
			messaging.MetaCausationID: "raw-cause",
		}))
		if !rawOK || rawSt.TraceID != "raw-trace" || rawSt.CurrentStepID != "raw-cause" {
			t.Fatalf("unexpected raw header state: ok=%v state=%+v", rawOK, rawSt)
		}
	})

	t.Run("WithPolicy rehydrates distinct policy steps without colliding on shared event", func(t *testing.T) {
		t.Parallel()

		rec, recErr := choreo.NewRecorder()

		if recErr != nil {

			t.Fatalf("NewRecorder: %v", recErr)

		}
		eventID := uuid.New()
		traceID := uuid.New().String()

		flowCtx := choreo.WithFlowKey(context.Background(), "policy-outbox-flow")
		rec.BoundedContext("payouts").RecordStep(flowCtx, &choreo.Step{
			StepID:  eventID.String(),
			Kind:    choreo.KindEvent,
			Name:    "PayoutQueued",
			FlowKey: "policy-outbox-flow",
		})
		rec.BindTraceState("evt:"+eventID.String(), choreo.TraceState{
			TraceID:       traceID,
			CurrentStepID: eventID.String(),
			FlowKey:       "policy-outbox-flow",
		})

		pe := store.PersistedEvent{
			StreamType: "Payout",
			StreamID:   "pay-1",
			EventID:    eventID,
			EventType:  "PayoutQueued",
			TraceID:    store.NullString{String: traceID, Valid: true},
		}

		var policyAStep, policyBStep string
		wA, err := trace.WrapTxReactor(rec, "payouts", &stubTxReactor{
			fn: func(ctx context.Context, _ pgx.Tx, _ store.PersistedEvent) error {
				st, _ := choreo.TraceStateFromContext(ctx)
				policyAStep = st.CurrentStepID
				return nil
			},
		}, trace.WithPolicyName("PayoutDispatchPolicy"))
		if err != nil {
			t.Fatalf("WrapTxReactor wA: %v", err)
		}
		wB, err := trace.WrapTxReactor(rec, "payouts", &stubTxReactor{
			fn: func(ctx context.Context, _ pgx.Tx, _ store.PersistedEvent) error {
				st, _ := choreo.TraceStateFromContext(ctx)
				policyBStep = st.CurrentStepID
				return nil
			},
		}, trace.WithPolicyName("PayoutAuditPolicy"))
		if err != nil {
			t.Fatalf("WrapTxReactor wB: %v", err)
		}

		if err := wA.React(context.Background(), nil, pe); err != nil {
			t.Fatalf("wA.React: %v", err)
		}
		if err := wB.React(context.Background(), nil, pe); err != nil {
			t.Fatalf("wB.React: %v", err)
		}
		if policyAStep == "" || policyBStep == "" || policyAStep == policyBStep || policyAStep == eventID.String() {
			t.Fatalf("expected distinct policy step IDs (a=%q b=%q event=%q)", policyAStep, policyBStep, eventID.String())
		}

		meta := map[string]string{
			messaging.MetaEventID:     eventID.String(),
			messaging.MetaCausationID: eventID.String(),
			messaging.MetaTraceID:     traceID,
		}

		stA, ok := choreo.TraceStateFromContext(trace.ForMessageMetadata(context.Background(), rec, meta, trace.WithPolicy("payouts", "PayoutDispatchPolicy")))
		if !ok || stA.CurrentStepID != policyAStep || stA.FlowKey != "policy-outbox-flow" || stA.TraceID != traceID {
			t.Fatalf("WithPolicy A mismatch: ok=%v state=%+v wantStep=%q", ok, stA, policyAStep)
		}
		stB, ok := choreo.TraceStateFromContext(trace.ForMessageMetadata(context.Background(), rec, meta, trace.WithPolicy("payouts", "PayoutAuditPolicy")))
		if !ok || stB.CurrentStepID != policyBStep {
			t.Fatalf("WithPolicy B mismatch: ok=%v state=%+v wantStep=%q", ok, stB, policyBStep)
		}

		// Causation-only lookup with WithPolicy resolves the policy step without rescuing TraceID.
		metaCauseOnly := map[string]string{messaging.MetaCausationID: eventID.String()}
		stCause, ok := choreo.TraceStateFromContext(trace.ForMessageMetadata(context.Background(), rec, metaCauseOnly, trace.WithPolicy("payouts", "PayoutDispatchPolicy")))
		if !ok || stCause.CurrentStepID != policyAStep || stCause.TraceID != "" {
			t.Fatalf("WithPolicy causation-only mismatch: ok=%v state=%+v wantStep=%q", ok, stCause, policyAStep)
		}

		// Without WithPolicy, fallback uses the event step.
		for _, tc := range []struct {
			name string
			opts []trace.MessageMetadataOption
		}{
			{name: "no option", opts: nil},
			{name: "nil option", opts: []trace.MessageMetadataOption{nil}},
		} {
			st, fallbackOK := choreo.TraceStateFromContext(trace.ForMessageMetadata(context.Background(), rec, meta, tc.opts...))
			if !fallbackOK || st.CurrentStepID != eventID.String() || st.TraceID != traceID {
				t.Fatalf("%s: expected fallback to event step %q, got ok=%v state=%+v", tc.name, eventID.String(), fallbackOK, st)
			}
		}

		// WithPolicy with unknown policy or blank args leaves CurrentStepID empty and never falls back to evtKey/cmdKey.
		for _, tc := range []struct {
			name string
			opts []trace.MessageMetadataOption
		}{
			{name: "unknown policy", opts: []trace.MessageMetadataOption{trace.WithPolicy("payouts", "OtherPolicy")}},
			{name: "blank bc", opts: []trace.MessageMetadataOption{trace.WithPolicy("", "PayoutDispatchPolicy")}},
			{name: "blank policy", opts: []trace.MessageMetadataOption{trace.WithPolicy("payouts", "")}},
		} {
			st, ok := choreo.TraceStateFromContext(trace.ForMessageMetadata(context.Background(), rec, meta, tc.opts...))
			if !ok || st.CurrentStepID != "" || st.TraceID != traceID || st.FlowKey != "" {
				t.Fatalf("%s: expected empty step with wire trace %q, got ok=%v state=%+v", tc.name, traceID, ok, st)
			}
		}

		// WithPolicy clears existing FlowKey when wire TraceID differs from existing TraceID.
		diffCtx := choreo.WithTraceState(context.Background(), choreo.TraceState{
			TraceID:       "other-trace",
			CurrentStepID: "other-step",
			FlowKey:       "other-flow",
		})
		stDiff, ok := choreo.TraceStateFromContext(trace.ForMessageMetadata(diffCtx, rec, meta, trace.WithPolicy("payouts", "UnknownPolicy")))
		if !ok || stDiff.TraceID != traceID || stDiff.CurrentStepID != "" || stDiff.FlowKey != "" {
			t.Fatalf("WithPolicy mismatched trace = (%+v, %v), want TraceID=%q with empty step and flow", stDiff, ok, traceID)
		}

		// WithPolicy with nil recorder leaves CurrentStepID empty.
		stNilRec, ok := choreo.TraceStateFromContext(trace.ForMessageMetadata(context.Background(), nil, meta, trace.WithPolicy("payouts", "PayoutDispatchPolicy")))
		if !ok || stNilRec.TraceID != traceID || stNilRec.CurrentStepID != "" || stNilRec.FlowKey != "" {
			t.Fatalf("WithPolicy nil recorder = (%+v, %v), want TraceID=%q with empty step", stNilRec, ok, traceID)
		}

		// Relay reactor does not bind a policy step; WithPolicy leaves CurrentStepID empty.
		relayEvID := uuid.New()
		relayPE := store.PersistedEvent{StreamType: "Payout", StreamID: "pay-2", EventID: relayEvID, EventType: "PayoutQueued", TraceID: store.NullString{String: traceID, Valid: true}}
		rec.BindTraceState("evt:"+relayEvID.String(), choreo.TraceState{TraceID: traceID, CurrentStepID: relayEvID.String(), FlowKey: "relay-flow"})
		relay, err := trace.WrapTxReactor(rec, "payouts", &stubTxReactor{fn: func(context.Context, pgx.Tx, store.PersistedEvent) error { return nil }}, trace.WithPolicyName("RelayPolicy"), trace.WithReactorAsRelay())
		if err != nil {
			t.Fatalf("WrapTxReactor relay: %v", err)
		}
		if err := relay.React(context.Background(), nil, relayPE); err != nil {
			t.Fatalf("relay.React: %v", err)
		}
		if stRelay, ok := choreo.TraceStateFromContext(trace.ForMessageMetadata(context.Background(), rec, map[string]string{messaging.MetaEventID: relayEvID.String()}, trace.WithPolicy("payouts", "RelayPolicy"))); ok && stRelay.CurrentStepID != "" {
			t.Fatalf("relay must not bind policy key or fall back to event step: got ok=%v state=%+v", ok, stRelay)
		}
	})

	t.Run("WithPolicy preserves succeeded binding and child subtree across failed redelivery", func(t *testing.T) {
		t.Parallel()

		rec, recErr := choreo.NewRecorder()

		if recErr != nil {

			t.Fatalf("NewRecorder: %v", recErr)

		}
		eventID := uuid.New()
		traceID := uuid.New().String()
		flowKey := "policy-redelivery-flow"

		rec.BoundedContext("payouts").RecordStep(choreo.WithFlowKey(context.Background(), flowKey), &choreo.Step{
			StepID:  eventID.String(),
			Kind:    choreo.KindEvent,
			Name:    "PayoutQueued",
			FlowKey: flowKey,
		})
		rec.BindTraceState("evt:"+eventID.String(), choreo.TraceState{
			TraceID:       traceID,
			CurrentStepID: eventID.String(),
			FlowKey:       flowKey,
		})

		pe := store.PersistedEvent{
			StreamType: "Payout",
			StreamID:   "pay-redeliver-1",
			EventID:    eventID,
			EventType:  "PayoutQueued",
			TraceID:    store.NullString{String: traceID, Valid: true},
		}

		redeliveryErr := errors.New("transient broker failure")
		var attempt int
		var succeededStepID, failedStepID string
		wrapped, err := trace.WrapTxReactor(rec, "payouts", &stubTxReactor{
			fn: func(ctx context.Context, _ pgx.Tx, _ store.PersistedEvent) error {
				attempt++
				st, _ := choreo.TraceStateFromContext(ctx)
				if attempt == 1 {
					succeededStepID = st.CurrentStepID
					return nil
				}
				failedStepID = st.CurrentStepID
				return redeliveryErr
			},
		}, trace.WithPolicyName("PayoutDispatchPolicy"))
		if err != nil {
			t.Fatalf("WrapTxReactor: %v", err)
		}

		if err := wrapped.React(context.Background(), nil, pe); err != nil {
			t.Fatalf("delivery 1 React: %v", err)
		}
		if err := wrapped.React(context.Background(), nil, pe); !errors.Is(err, redeliveryErr) {
			t.Fatalf("delivery 2 React err = %v, want %v", err, redeliveryErr)
		}
		if succeededStepID == "" || failedStepID == "" || succeededStepID == failedStepID {
			t.Fatalf("expected distinct policy steps (succeeded=%q failed=%q)", succeededStepID, failedStepID)
		}

		meta := map[string]string{
			messaging.MetaEventID:     eventID.String(),
			messaging.MetaCausationID: eventID.String(),
			messaging.MetaTraceID:     traceID,
		}
		rehydratedCtx := trace.ForMessageMetadata(
			context.Background(),
			rec,
			meta,
			trace.WithPolicy("payouts", "PayoutDispatchPolicy"),
		)
		st, ok := choreo.TraceStateFromContext(rehydratedCtx)
		if !ok || st.CurrentStepID != succeededStepID || st.TraceID != traceID || st.FlowKey != flowKey {
			t.Fatalf("WithPolicy returned ok=%v state=%+v, want succeeded step %q (trace=%q flow=%q)", ok, st, succeededStepID, traceID, flowKey)
		}

		rec.BoundedContext("payouts").RecordStep(rehydratedCtx, &choreo.Step{
			Kind: choreo.KindCommand,
			Name: "DispatchPayout",
		})

		snap, err := rec.Compile()
		if err != nil {
			t.Fatalf("Compile: %v", err)
		}
		var sawSucceededPolicy, sawChildCmd, sawChildUnderRejected bool
		var succeededPolicyNodeID string
		rejectedPolicyNodeIDs := make(map[string]bool)
		for i := range snap.Nodes {
			n := snap.Nodes[i]
			if n.Kind == choreo.KindPolicy && n.Name == "PayoutDispatchPolicy" {
				if n.Outcome == choreo.OutcomeSucceeded {
					sawSucceededPolicy = true
					succeededPolicyNodeID = n.ID
				}
				if n.Outcome == choreo.OutcomeRejected {
					rejectedPolicyNodeIDs[n.ID] = true
				}
			}
		}
		for i := range snap.Nodes {
			n := snap.Nodes[i]
			if n.Kind == choreo.KindCommand && n.Name == "DispatchPayout" {
				if n.ParentID == succeededPolicyNodeID {
					sawChildCmd = true
				}
				if rejectedPolicyNodeIDs[n.ParentID] {
					sawChildUnderRejected = true
				}
			}
		}
		if !sawSucceededPolicy || !sawChildCmd || sawChildUnderRejected {
			t.Fatalf(
				"unexpected compiled snapshot (sawPolOK=%v sawChildCmd=%v sawChildUnderRejected=%v): %+v",
				sawSucceededPolicy,
				sawChildCmd,
				sawChildUnderRejected,
				snap.Nodes,
			)
		}
	})

	t.Run("WithPolicy preserves first succeeded binding and child subtree across duplicate successful redelivery", func(t *testing.T) {
		t.Parallel()

		rec, recErr := choreo.NewRecorder()

		if recErr != nil {

			t.Fatalf("NewRecorder: %v", recErr)

		}
		eventID := uuid.New()
		traceID := uuid.New().String()
		flowKey := "policy-dup-success-flow"

		rec.BoundedContext("payouts").RecordStep(choreo.WithFlowKey(context.Background(), flowKey), &choreo.Step{
			StepID:  eventID.String(),
			Kind:    choreo.KindEvent,
			Name:    "PayoutQueued",
			FlowKey: flowKey,
		})
		rec.BindTraceState("evt:"+eventID.String(), choreo.TraceState{
			TraceID:       traceID,
			CurrentStepID: eventID.String(),
			FlowKey:       flowKey,
		})

		pe := store.PersistedEvent{
			StreamType: "Payout",
			StreamID:   "pay-dup-ok-1",
			EventID:    eventID,
			EventType:  "PayoutQueued",
			TraceID:    store.NullString{String: traceID, Valid: true},
		}

		var stepIDs []string
		wrapped, err := trace.WrapReactor(rec, "payouts", &namedStubReactor{
			name: "PayoutDispatchPolicy",
			fn: func(ctx context.Context, _ store.PersistedEvent) error {
				st, _ := choreo.TraceStateFromContext(ctx)
				stepIDs = append(stepIDs, st.CurrentStepID)
				return nil
			},
		})
		if err != nil {
			t.Fatalf("WrapReactor: %v", err)
		}

		if err := wrapped.React(context.Background(), pe); err != nil {
			t.Fatalf("delivery 1 React: %v", err)
		}
		if err := wrapped.React(context.Background(), pe); err != nil {
			t.Fatalf("delivery 2 React: %v", err)
		}
		if len(stepIDs) != 2 || stepIDs[0] == "" || stepIDs[1] == "" || stepIDs[0] == stepIDs[1] {
			t.Fatalf("expected two distinct policy steps, got %v", stepIDs)
		}
		firstStepID, secondStepID := stepIDs[0], stepIDs[1]

		meta := map[string]string{
			messaging.MetaEventID:     eventID.String(),
			messaging.MetaCausationID: eventID.String(),
			messaging.MetaTraceID:     traceID,
		}
		rehydratedCtx := trace.ForMessageMetadata(
			context.Background(),
			rec,
			meta,
			trace.WithPolicy("payouts", "PayoutDispatchPolicy"),
		)
		st, ok := choreo.TraceStateFromContext(rehydratedCtx)
		if !ok || st.CurrentStepID != firstStepID || st.TraceID != traceID || st.FlowKey != flowKey {
			t.Fatalf("WithPolicy = (ok=%v, %+v), want first succeeded step %q (trace=%q flow=%q)", ok, st, firstStepID, traceID, flowKey)
		}

		rec.BoundedContext("payouts").RecordStep(rehydratedCtx, &choreo.Step{
			Kind: choreo.KindCommand,
			Name: "DispatchPayout",
		})

		var childRawParentID string
		for _, n := range rec.RawNodes() {
			if n.Kind == choreo.KindCommand && n.Name == "DispatchPayout" {
				childRawParentID = n.ParentID
			}
		}
		if childRawParentID != firstStepID {
			t.Fatalf("child command raw ParentID = %q, want first succeeded step %q (not %q)", childRawParentID, firstStepID, secondStepID)
		}

		snap, err := rec.Compile()
		if err != nil {
			t.Fatalf("Compile: %v", err)
		}
		var policyNodeID, childParentID string
		for _, n := range snap.Nodes {
			if n.Kind == choreo.KindPolicy && n.Name == "PayoutDispatchPolicy" && n.Outcome == choreo.OutcomeSucceeded && policyNodeID == "" {
				policyNodeID = n.ID
			}
			if n.Kind == choreo.KindCommand && n.Name == "DispatchPayout" {
				childParentID = n.ParentID
			}
		}
		if policyNodeID == "" || childParentID != policyNodeID {
			t.Fatalf("child command compiled ParentID = %q, want policy node %q", childParentID, policyNodeID)
		}
	})

	t.Run("WithPolicy skips binding on failed initial delivery and binds subsequent success", func(t *testing.T) {
		t.Parallel()

		rec, recErr := choreo.NewRecorder()

		if recErr != nil {

			t.Fatalf("NewRecorder: %v", recErr)

		}
		eventID := uuid.New()
		traceID := uuid.New().String()
		rec.BindTraceState("evt:"+eventID.String(), choreo.TraceState{
			TraceID:       traceID,
			CurrentStepID: eventID.String(),
			FlowKey:       "policy-retry-flow",
		})

		pe := store.PersistedEvent{
			StreamType: "Payout",
			StreamID:   "pay-retry-1",
			EventID:    eventID,
			EventType:  "PayoutQueued",
			TraceID:    store.NullString{String: traceID, Valid: true},
		}

		boom := errors.New("initial failure")
		var attempt int
		var succeededStepID string
		wrapped, err := trace.WrapReactor(rec, "payouts", &namedStubReactor{
			name: "PayoutDispatchPolicy",
			fn: func(ctx context.Context, _ store.PersistedEvent) error {
				attempt++
				if attempt == 1 {
					return boom
				}
				st, _ := choreo.TraceStateFromContext(ctx)
				succeededStepID = st.CurrentStepID
				return nil
			},
		})
		if err != nil {
			t.Fatalf("WrapReactor: %v", err)
		}

		meta := map[string]string{
			messaging.MetaEventID: eventID.String(),
			messaging.MetaTraceID: traceID,
		}
		if err := wrapped.React(context.Background(), pe); !errors.Is(err, boom) {
			t.Fatalf("attempt 1 React err = %v, want %v", err, boom)
		}
		stAfterFail, ok := choreo.TraceStateFromContext(
			trace.ForMessageMetadata(context.Background(), rec, meta, trace.WithPolicy("payouts", "PayoutDispatchPolicy")),
		)
		if !ok || stAfterFail.CurrentStepID != "" || stAfterFail.TraceID != traceID {
			t.Fatalf("after failed attempt 1, expected empty step with wire trace %q, got ok=%v state=%+v", traceID, ok, stAfterFail)
		}

		if err := wrapped.React(context.Background(), pe); err != nil {
			t.Fatalf("attempt 2 React: %v", err)
		}
		stAfterOK, ok := choreo.TraceStateFromContext(
			trace.ForMessageMetadata(context.Background(), rec, meta, trace.WithPolicy("payouts", "PayoutDispatchPolicy")),
		)
		if !ok || stAfterOK.CurrentStepID != succeededStepID {
			t.Fatalf("after succeeded attempt 2, got ok=%v state=%+v, want %q", ok, stAfterOK, succeededStepID)
		}
	})

	t.Run("fallback keeps incoming trace and step consistent without mixing existing context", func(t *testing.T) {
		t.Parallel()

		existingCtx := choreo.WithTraceState(context.Background(), choreo.TraceState{
			TraceID:       "tA",
			CurrentStepID: "stepA",
			FlowKey:       "flowA",
		})
		flowOnlyCtx := choreo.WithFlowKey(context.Background(), "flowA")
		emptyRec, err := choreo.NewRecorder()
		if err != nil {
			t.Fatalf("NewRecorder: %v", err)
		}

		cases := []struct {
			name string
			ctx  context.Context
			rec  *choreo.Recorder
			meta map[string]string
			want choreo.TraceState
		}{
			{
				name: "nil recorder switches trace, step, and clears flowKey",
				ctx:  existingCtx,
				rec:  nil,
				meta: map[string]string{
					messaging.MetaTraceID: "tB",
					messaging.MetaEventID: "evB",
				},
				want: choreo.TraceState{TraceID: "tB", CurrentStepID: "evB"},
			},
			{
				name: "cache miss switches trace, causation step, and clears flowKey",
				ctx:  existingCtx,
				rec:  emptyRec,
				meta: map[string]string{
					messaging.MetaTraceID:     "tB",
					messaging.MetaCausationID: "cmdB",
				},
				want: choreo.TraceState{TraceID: "tB", CurrentStepID: "cmdB"},
			},
			{
				name: "different trace without step headers clears existing step and flowKey",
				ctx:  existingCtx,
				rec:  nil,
				meta: map[string]string{
					messaging.MetaTraceID: "tB",
				},
				want: choreo.TraceState{TraceID: "tB"},
			},
			{
				name: "same trace prefers incoming event step and preserves flowKey",
				ctx:  existingCtx,
				rec:  nil,
				meta: map[string]string{
					messaging.MetaTraceID: "tA",
					messaging.MetaEventID: "evA2",
				},
				want: choreo.TraceState{TraceID: "tA", CurrentStepID: "evA2", FlowKey: "flowA"},
			},
			{
				name: "same trace without step headers preserves existing step and flowKey",
				ctx:  existingCtx,
				rec:  nil,
				meta: map[string]string{
					messaging.MetaTraceID: "tA",
				},
				want: choreo.TraceState{TraceID: "tA", CurrentStepID: "stepA", FlowKey: "flowA"},
			},
			{
				name: "missing trace header prefers incoming step and keeps existing trace and flowKey",
				ctx:  existingCtx,
				rec:  nil,
				meta: map[string]string{
					messaging.MetaEventID: "evA2",
				},
				want: choreo.TraceState{TraceID: "tA", CurrentStepID: "evA2", FlowKey: "flowA"},
			},
			{
				name: "flow-only context preserves flowKey when adopting incoming trace and step",
				ctx:  flowOnlyCtx,
				rec:  nil,
				meta: map[string]string{
					messaging.MetaTraceID: "tB",
					messaging.MetaEventID: "evB",
				},
				want: choreo.TraceState{TraceID: "tB", CurrentStepID: "evB", FlowKey: "flowA"},
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()

				got, ok := choreo.TraceStateFromContext(trace.ForMessageMetadata(tc.ctx, tc.rec, tc.meta))
				if !ok || got != tc.want {
					t.Fatalf("ForMessageMetadata = (%+v, %v), want (%+v, true)", got, ok, tc.want)
				}
			})
		}
	})

	t.Run("event cache hit never rescues missing wire trace id", func(t *testing.T) {
		t.Parallel()

		rec, recErr := choreo.NewRecorder()

		if recErr != nil {

			t.Fatalf("NewRecorder: %v", recErr)

		}
		eventID := uuid.New().String()
		rec.BindTraceState("evt:"+eventID, choreo.TraceState{
			TraceID:       "cached-trace",
			CurrentStepID: eventID,
			FlowKey:       "cached-flow",
		})

		got, ok := choreo.TraceStateFromContext(trace.ForMessageMetadata(context.Background(), rec, map[string]string{
			messaging.MetaEventID: eventID,
		}))
		if !ok || got.TraceID != "" || got.CurrentStepID != eventID || got.FlowKey != "cached-flow" {
			t.Fatalf("ForMessageMetadata evt hit without wire trace = (%+v, %v), want empty TraceID", got, ok)
		}

		gotTrim, ok := choreo.TraceStateFromContext(trace.ForMessageMetadata(context.Background(), rec, map[string]string{
			messaging.MetaEventID: eventID,
			messaging.MetaTraceID: "  wire-trace  ",
		}))
		if !ok || gotTrim.TraceID != "wire-trace" || gotTrim.CurrentStepID != eventID || gotTrim.FlowKey != "cached-flow" {
			t.Fatalf("ForMessageMetadata evt hit with padded wire trace = (%+v, %v)", gotTrim, ok)
		}
	})
}

func TestForEvent_StrictWireTraceID(t *testing.T) {
	t.Parallel()

	t.Run("evtKey hit trims wire TraceID, prefers it over existing, and never rescues missing wire TraceID", func(t *testing.T) {
		t.Parallel()

		rec, recErr := choreo.NewRecorder()

		if recErr != nil {

			t.Fatalf("NewRecorder: %v", recErr)

		}
		evID := uuid.New()
		rec.BindTraceState("evt:"+evID.String(), choreo.TraceState{
			TraceID:       "cached-evt-trace",
			CurrentStepID: evID.String(),
			FlowKey:       "evt-flow",
		})

		gotMissing, ok := choreo.TraceStateFromContext(trace.ForEvent(context.Background(), rec, store.PersistedEvent{
			EventID: evID,
		}))
		if !ok || gotMissing.TraceID != "" || gotMissing.CurrentStepID != evID.String() || gotMissing.FlowKey != "evt-flow" {
			t.Fatalf("ForEvent missing wire TraceID = (%+v, %v)", gotMissing, ok)
		}

		existingCtx := choreo.WithTraceState(context.Background(), choreo.TraceState{
			TraceID:       "existing-trace",
			CurrentStepID: "existing-step",
			FlowKey:       "existing-flow",
		})
		gotTrimmed, ok := choreo.TraceStateFromContext(trace.ForEvent(existingCtx, rec, store.PersistedEvent{
			EventID: evID,
			TraceID: store.NullString{String: "  wire-trace  ", Valid: true},
		}))
		if !ok || gotTrimmed.TraceID != "wire-trace" || gotTrimmed.CurrentStepID != evID.String() || gotTrimmed.FlowKey != "evt-flow" {
			t.Fatalf("ForEvent trimmed wire TraceID = (%+v, %v)", gotTrimmed, ok)
		}
	})

	t.Run("cmdKey lookup borrows only FlowKey and never rescues missing wire TraceID", func(t *testing.T) {
		t.Parallel()

		rec, recErr := choreo.NewRecorder()

		if recErr != nil {

			t.Fatalf("NewRecorder: %v", recErr)

		}
		evID := uuid.New()
		cmdID := uuid.New().String()
		rec.BindTraceState("cmd:"+cmdID, choreo.TraceState{
			TraceID:       "cached-cmd-trace",
			CurrentStepID: "cmd-step",
			FlowKey:       "cmd-flow",
		})

		got, ok := choreo.TraceStateFromContext(trace.ForEvent(context.Background(), rec, store.PersistedEvent{
			EventID:     evID,
			CausationID: store.NullString{String: cmdID, Valid: true},
		}))
		if !ok || got.TraceID != "" || got.CurrentStepID != evID.String() || got.FlowKey != "cmd-flow" {
			t.Fatalf("ForEvent cmdKey fallback = (%+v, %v)", got, ok)
		}
	})

	t.Run("forEventWithTx does not rescue missing wire TraceID from buffered tx state", func(t *testing.T) {
		t.Parallel()

		rec, recErr := choreo.NewRecorder()

		if recErr != nil {

			t.Fatalf("NewRecorder: %v", recErr)

		}
		wrappedStore := trace.WrapEventStore(rec, "ordering", &fakeEventStore{})
		beginner := trace.WrapTxBeginner(rec, &fakeTxBeginner{})
		tx, err := beginner.BeginTx(context.Background(), pgx.TxOptions{})
		if err != nil {
			t.Fatalf("BeginTx: %v", err)
		}
		defer func() {
			if rbErr := tx.Rollback(context.Background()); rbErr != nil {
				t.Errorf("Rollback: %v", rbErr)
			}
		}()

		evID := uuid.New()
		ctx := choreo.WithTraceState(context.Background(), choreo.TraceState{
			TraceID:       "buffered-trace",
			CurrentStepID: "cmd-1",
			FlowKey:       "tx-flow",
		})
		if _, err := wrappedStore.Append(ctx, tx, store.NoStream(), []store.Event{{
			EventID:      evID,
			StreamType:   "Order",
			StreamID:     "ord-strict-tx",
			EventType:    "OrderPlaced",
			EventVersion: 1,
			TraceID:      store.NullString{String: "buffered-trace", Valid: true},
		}}); err != nil {
			t.Fatalf("Append: %v", err)
		}

		var gotState choreo.TraceState
		reactor, err := trace.WrapTxReactor(rec, "payments", &stubTxReactor{
			fn: func(rCtx context.Context, _ pgx.Tx, _ store.PersistedEvent) error {
				gotState, _ = choreo.TraceStateFromContext(rCtx)
				return nil
			},
		}, trace.WithReactorAsRelay())
		if err != nil {
			t.Fatalf("WrapTxReactor: %v", err)
		}

		peMissing := store.PersistedEvent{
			EventID:    evID,
			StreamType: "Order",
			StreamID:   "ord-strict-tx",
			EventType:  "OrderPlaced",
		}
		if err := reactor.React(context.Background(), tx, peMissing); err != nil {
			t.Fatalf("React missing trace: %v", err)
		}
		if gotState.TraceID != "" || gotState.CurrentStepID != evID.String() || gotState.FlowKey != "tx-flow" {
			t.Fatalf("forEventWithTx missing wire TraceID = %+v, want empty TraceID with evID and tx-flow", gotState)
		}

		pePadded := peMissing
		pePadded.TraceID = store.NullString{String: "  wire-tx-trace  ", Valid: true}
		if err := reactor.React(context.Background(), tx, pePadded); err != nil {
			t.Fatalf("React padded trace: %v", err)
		}
		if gotState.TraceID != "wire-tx-trace" || gotState.CurrentStepID != evID.String() || gotState.FlowKey != "tx-flow" {
			t.Fatalf("forEventWithTx padded wire TraceID = %+v, want wire-tx-trace", gotState)
		}
	})
}
