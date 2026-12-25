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

	rec := choreo.NewRecorder()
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
	wrapped := trace.WrapTxReactor(rec, "ordering", &stubTxReactor{
		fn: func(ctx context.Context, _ pgx.Tx, ev store.PersistedEvent) error {
			gotState, gotOK = choreo.TraceStateFromContext(ctx)
			if ev.StreamID != "ord-101" {
				return errors.New("unexpected stream id")
			}
			return nil
		},
	}, trace.WithPolicyName("DispatchOrderFollowUps"))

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

		rec := choreo.NewRecorder()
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

		wrapped := trace.WrapTxReactor(rec, "ordering", &stubTxReactor{
			fn: func(ctx context.Context, _ pgx.Tx, _ store.PersistedEvent) error {
				buf := trace.NewTxBuffer(rec, "ordering")
				buf.RecordEventEmission(ctx, "CmdQueued", nil, trace.WithEventStepID("evt-discarded"))
				buf.Discard()
				return boom
			},
		})

		err := wrapped.React(context.Background(), nil, pe)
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

		rec := choreo.NewRecorder()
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

		wrapped := trace.WrapTxReactor(rec, "ordering", &stubTxReactor{
			fn: func(ctx context.Context, _ pgx.Tx, _ store.PersistedEvent) error {
				buf := trace.NewTxBuffer(rec, "ordering")
				buf.RecordEventEmission(ctx, "OutboxCommandQueued", nil, trace.WithEventStepID("evt-committed-1"))
				buf.Commit()
				return nil
			},
		})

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

	rec := choreo.NewRecorder()
	inner := &stubTxReactor{
		fn: func(ctx context.Context, _ pgx.Tx, _ store.PersistedEvent) error {
			if _, ok := choreo.TraceStateFromContext(ctx); !ok {
				return errors.New("expected trace state forwarded in relay mode")
			}
			return nil
		},
	}

	if got := trace.WrapTxReactor(nil, "ordering", inner); got != inner {
		t.Fatalf("expected inner returned unchanged when rec is nil")
	}
	if got := trace.WrapTxReactor(rec, "ordering", nil); got != nil {
		t.Fatalf("expected nil returned when inner is nil")
	}

	eventID := uuid.New()
	traceID := uuid.New().String()
	relay := trace.WrapTxReactor(rec, "ordering", inner, trace.WithReactorAsRelay())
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

		rec := choreo.NewRecorder()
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

	t.Run("falls back to causation id and raw headers when recorder has no entry", func(t *testing.T) {
		t.Parallel()

		rec := choreo.NewRecorder()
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
		if st.TraceID != "trace-from-cmd" || st.CurrentStepID != "step-cmd-1" || st.FlowKey != "cmd-flow" {
			t.Fatalf("unexpected cmd-linked state: %+v", st)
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

		rec := choreo.NewRecorder()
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
		wA := trace.WrapTxReactor(rec, "payouts", &stubTxReactor{
			fn: func(ctx context.Context, _ pgx.Tx, _ store.PersistedEvent) error {
				st, _ := choreo.TraceStateFromContext(ctx)
				policyAStep = st.CurrentStepID
				return nil
			},
		}, trace.WithPolicyName("PayoutDispatchPolicy"))
		wB := trace.WrapTxReactor(rec, "payouts", &stubTxReactor{
			fn: func(ctx context.Context, _ pgx.Tx, _ store.PersistedEvent) error {
				st, _ := choreo.TraceStateFromContext(ctx)
				policyBStep = st.CurrentStepID
				return nil
			},
		}, trace.WithPolicyName("PayoutAuditPolicy"))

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

		// Causation-only lookup with WithPolicy also resolves the policy step.
		metaCauseOnly := map[string]string{messaging.MetaCausationID: eventID.String()}
		stCause, ok := choreo.TraceStateFromContext(trace.ForMessageMetadata(context.Background(), rec, metaCauseOnly, trace.WithPolicy("payouts", "PayoutDispatchPolicy")))
		if !ok || stCause.CurrentStepID != policyAStep {
			t.Fatalf("WithPolicy causation-only mismatch: ok=%v state=%+v wantStep=%q", ok, stCause, policyAStep)
		}

		// Without WithPolicy, unknown policy, or blank option args -> falls back cleanly to event step.
		for _, tc := range []struct {
			name string
			opts []trace.MessageMetadataOption
		}{
			{name: "no option", opts: nil},
			{name: "nil option", opts: []trace.MessageMetadataOption{nil}},
			{name: "unknown policy", opts: []trace.MessageMetadataOption{trace.WithPolicy("payouts", "OtherPolicy")}},
			{name: "blank bc", opts: []trace.MessageMetadataOption{trace.WithPolicy("", "PayoutDispatchPolicy")}},
			{name: "blank policy", opts: []trace.MessageMetadataOption{trace.WithPolicy("payouts", "")}},
		} {
			st, fallbackOK := choreo.TraceStateFromContext(trace.ForMessageMetadata(context.Background(), rec, meta, tc.opts...))
			if !fallbackOK || st.CurrentStepID != eventID.String() {
				t.Fatalf("%s: expected fallback to event step %q, got ok=%v state=%+v", tc.name, eventID.String(), fallbackOK, st)
			}
		}

		// Relay reactor does not bind a policy step.
		relayEvID := uuid.New()
		relayPE := store.PersistedEvent{StreamType: "Payout", StreamID: "pay-2", EventID: relayEvID, EventType: "PayoutQueued", TraceID: store.NullString{String: traceID, Valid: true}}
		rec.BindTraceState("evt:"+relayEvID.String(), choreo.TraceState{TraceID: traceID, CurrentStepID: relayEvID.String(), FlowKey: "relay-flow"})
		relay := trace.WrapTxReactor(rec, "payouts", &stubTxReactor{fn: func(context.Context, pgx.Tx, store.PersistedEvent) error { return nil }}, trace.WithPolicyName("RelayPolicy"), trace.WithReactorAsRelay())
		if err := relay.React(context.Background(), nil, relayPE); err != nil {
			t.Fatalf("relay.React: %v", err)
		}
		stRelay, ok := choreo.TraceStateFromContext(trace.ForMessageMetadata(context.Background(), rec, map[string]string{messaging.MetaEventID: relayEvID.String()}, trace.WithPolicy("payouts", "RelayPolicy")))
		if !ok || stRelay.CurrentStepID != relayEvID.String() {
			t.Fatalf("relay should not bind policy key: got ok=%v state=%+v want=%q", ok, stRelay, relayEvID.String())
		}
	})

	t.Run("WithPolicy preserves succeeded binding and child subtree across failed redelivery", func(t *testing.T) {
		t.Parallel()

		rec := choreo.NewRecorder()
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
		wrapped := trace.WrapTxReactor(rec, "payouts", &stubTxReactor{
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

	t.Run("WithPolicy skips binding on failed initial delivery and binds subsequent success", func(t *testing.T) {
		t.Parallel()

		rec := choreo.NewRecorder()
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
		wrapped := trace.WrapReactor(rec, "payouts", &namedStubReactor{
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
		if !ok || stAfterFail.CurrentStepID != eventID.String() {
			t.Fatalf("after failed attempt 1, expected fallback to event step %q, got ok=%v state=%+v", eventID.String(), ok, stAfterFail)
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
		emptyRec := choreo.NewRecorder()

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
}
