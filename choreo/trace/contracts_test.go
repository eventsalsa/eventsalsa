package trace_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/choreo/spec"
	"eventsalsa.dev/choreo/trace"
	"eventsalsa.dev/cqrs/messaging"
	"eventsalsa.dev/cqrs/persistence"
)

func TestContractAndPolicyHelpers_ValidationParityWithNilRecorder(t *testing.T) {
	t.Parallel()

	rec, err := choreo.NewRecorder()
	if err != nil {
		t.Fatalf("NewRecorder: %v", err)
	}
	noop := func(context.Context) error { return nil }

	for _, recorder := range []*choreo.Recorder{rec, nil} {
		label := "with_rec"
		if recorder == nil {
			label = "nil_rec"
		}
		t.Run(label, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()

			// RunOutboundContract
			for _, tc := range []struct {
				name, bc, contract, acl string
				fn                      func(context.Context) error
			}{
				{name: "out empty bc", bc: " ", contract: "c.v1", acl: "Out ACL", fn: noop},
				{name: "out empty contract", bc: "orders", contract: "", acl: "Out ACL", fn: noop},
				{name: "out empty aclName", bc: "orders", contract: "c.v1", acl: " ", fn: noop},
				{name: "out nil fn", bc: "orders", contract: "c.v1", acl: "Out ACL", fn: nil},
			} {
				if err := trace.RunOutboundContract(ctx, recorder, tc.bc, tc.contract, tc.acl, tc.fn); err == nil {
					t.Fatalf("expected error for %s (%s)", label, tc.name)
				}
			}

			// RunInboundContract
			for _, tc := range []struct {
				name, bc, contract, acl string
				fn                      func(context.Context) error
			}{
				{name: "in empty bc", bc: "", contract: "c.v1", acl: "In ACL", fn: noop},
				{name: "in empty contract", bc: "billing", contract: " ", acl: "In ACL", fn: noop},
				{name: "in empty aclName", bc: "billing", contract: "c.v1", acl: "", fn: noop},
				{name: "in nil fn", bc: "billing", contract: "c.v1", acl: "In ACL", fn: nil},
			} {
				if err := trace.RunInboundContract(ctx, recorder, tc.bc, tc.contract, tc.acl, nil, tc.fn); err == nil {
					t.Fatalf("expected error for %s (%s)", label, tc.name)
				}
			}

			// RunPolicy
			for _, tc := range []struct {
				name, bc, policy string
				fn               func(context.Context) error
			}{
				{name: "pol empty bc", bc: " ", policy: "P", fn: noop},
				{name: "pol empty policyName", bc: "billing", policy: "", fn: noop},
				{name: "pol nil fn", bc: "billing", policy: "P", fn: nil},
			} {
				if err := trace.RunPolicy(ctx, recorder, tc.bc, tc.policy, nil, tc.fn); err == nil {
					t.Fatalf("expected error for %s (%s)", label, tc.name)
				}
			}
		})
	}

	t.Run("nil recorder invokes callbacks cleanly", func(t *testing.T) {
		t.Parallel()
		calls := 0
		fn := func(context.Context) error { calls++; return nil }
		if err := trace.RunOutboundContract(nil, nil, "orders", "c.v1", "Out ACL", fn); err != nil { //nolint:staticcheck // testing nil ctx
			t.Fatalf("RunOutboundContract(nil): %v", err)
		}
		if err := trace.RunInboundContract(nil, nil, "billing", "c.v1", "In ACL", nil, fn); err != nil { //nolint:staticcheck // testing nil ctx
			t.Fatalf("RunInboundContract(nil): %v", err)
		}
		if err := trace.RunPolicy(nil, nil, "billing", "SyncPolicy", nil, fn); err != nil { //nolint:staticcheck // testing nil ctx
			t.Fatalf("RunPolicy(nil): %v", err)
		}
		if calls != 3 {
			t.Fatalf("calls = %d, want 3", calls)
		}
	})
}

func TestContractAndPolicyHelpers_LineageErrorPanicAndRedelivery(t *testing.T) {
	t.Parallel()

	t.Run("causal lineage and policyKey binding across contract hop", func(t *testing.T) {
		t.Parallel()
		rec, err := choreo.NewRecorder()
		if err != nil {
			t.Fatalf("NewRecorder: %v", err)
		}

		// Emit a state-based event and capture its wire metadata via StateEventContext.
		var wireMeta map[string]string
		inner := persistence.NewAdapter[sampleState, any](func(ctx context.Context, id string, decide func(sampleState) ([]any, error)) error {
			if _, dErr := decide(sampleState{id: id}); dErr != nil {
				return dErr
			}
			evCtx, ok := trace.StateEventContext(ctx, "SampleCreated")
			if !ok {
				return errors.New("missing event context")
			}
			st, _ := choreo.TraceStateFromContext(evCtx)
			wireMeta = map[string]string{
				messaging.MetaTraceID: st.TraceID,
				messaging.MetaEventID: st.CurrentStepID,
			}
			return nil
		})
		adapter, err := trace.WrapStateAdapter(rec, "orders", inner, trace.WithStateEventNamer(sampleEventName))
		if err != nil {
			t.Fatalf("WrapStateAdapter: %v", err)
		}
		rootCtx := choreo.WithTraceState(context.Background(), choreo.TraceState{
			TraceID:       "trace-contract",
			CurrentStepID: "cmd-order-1",
			FlowKey:       "order-flow",
		})
		if err := execViaHandler(rootCtx, adapter, "ord-1", func(sampleState) ([]any, error) {
			return []any{sampleCreated{id: "ord-1"}}, nil
		}); err != nil {
			t.Fatalf("Handle: %v", err)
		}

		// Publish outbound contract carrying the event's TraceState.
		evCtx := trace.ForMessageMetadata(context.Background(), rec, wireMeta)
		var publishedMeta map[string]string
		if err := trace.RunOutboundContract(evCtx, rec, "orders", "orders.integration.sample_created.v1", "SampleCreated Outbound ACL", func(ieCtx context.Context) error {
			st, ok := choreo.TraceStateFromContext(ieCtx)
			if !ok {
				return errors.New("missing integration event trace state")
			}
			publishedMeta = map[string]string{
				messaging.MetaTraceID: st.TraceID,
				messaging.MetaEventID: st.CurrentStepID,
			}
			return nil
		}); err != nil {
			t.Fatalf("RunOutboundContract: %v", err)
		}

		// Consume inbound contract and run a policy; capture policy step ID.
		var policyStepID string
		if err := trace.RunInboundContract(context.Background(), rec, "billing", "orders.integration.sample_created.v1", "SampleCreated Inbound ACL", publishedMeta, func(inCtx context.Context) error {
			inSt, ok := choreo.TraceStateFromContext(inCtx)
			if !ok {
				return errors.New("missing inbound ACL trace state")
			}
			return trace.RunPolicy(inCtx, rec, "billing", "BillingSyncPolicy", map[string]string{
				messaging.MetaTraceID: inSt.TraceID,
				messaging.MetaEventID: inSt.CurrentStepID,
			}, func(polCtx context.Context) error {
				polSt, ok := choreo.TraceStateFromContext(polCtx)
				if !ok {
					return errors.New("missing policy trace state")
				}
				policyStepID = polSt.CurrentStepID
				return nil
			})
		}); err != nil {
			t.Fatalf("RunInboundContract: %v", err)
		}

		// Duplicate successful RunPolicy preserves the first succeeded policyKey binding.
		polLookupMeta := map[string]string{
			messaging.MetaTraceID: publishedMeta[messaging.MetaTraceID],
			messaging.MetaEventID: wireMeta[messaging.MetaEventID],
		}
		var firstPolID, secondPolID string
		if err := trace.RunPolicy(context.Background(), rec, "billing", "BillingSyncPolicy", polLookupMeta, func(polCtx context.Context) error {
			st, _ := choreo.TraceStateFromContext(polCtx)
			firstPolID = st.CurrentStepID
			return nil
		}); err != nil {
			t.Fatalf("first RunPolicy: %v", err)
		}
		if err := trace.RunPolicy(context.Background(), rec, "billing", "BillingSyncPolicy", polLookupMeta, func(polCtx context.Context) error {
			st, _ := choreo.TraceStateFromContext(polCtx)
			secondPolID = st.CurrentStepID
			return nil
		}); err != nil {
			t.Fatalf("second RunPolicy: %v", err)
		}
		if firstPolID == secondPolID {
			t.Fatalf("expected distinct policy step IDs per call, got %q", firstPolID)
		}
		resolved := trace.ForMessageMetadata(context.Background(), rec, polLookupMeta, trace.WithPolicy("billing", "BillingSyncPolicy"))
		resolvedSt, ok := choreo.TraceStateFromContext(resolved)
		if !ok || resolvedSt.CurrentStepID != firstPolID {
			t.Fatalf("WithPolicy resolved %+v, want first policy step %q", resolvedSt, firstPolID)
		}
		if policyStepID == "" {
			t.Fatal("expected non-empty inbound policy step ID")
		}

		// Verify outbound ACL -> integration event -> inbound ACL parenting.
		nodes := rec.RawNodes()
		var outACL, ie, inACL *choreo.RawNode
		for i := range nodes {
			n := &nodes[i]
			switch n.BoundaryRole {
			case choreo.BoundaryOutboundACL:
				outACL = n
			case choreo.BoundaryIntegrationEvent:
				ie = n
			case choreo.BoundaryInboundACL:
				inACL = n
			}
		}
		if outACL == nil || ie == nil || inACL == nil {
			t.Fatalf("missing boundary nodes: out=%v ie=%v in=%v", outACL, ie, inACL)
		}
		if outACL.ParentID != wireMeta[messaging.MetaEventID] {
			t.Fatalf("outbound ACL parentID = %q, want %q", outACL.ParentID, wireMeta[messaging.MetaEventID])
		}
		if ie.ParentID != outACL.ID || ie.Contract != "orders.integration.sample_created.v1" {
			t.Fatalf("unexpected integration event node: %+v", ie)
		}
		if inACL.ParentID != ie.ID || inACL.FlowKey != "order-flow" {
			t.Fatalf("unexpected inbound ACL node: %+v", inACL)
		}
	})

	t.Run("errors and panics record rejected and never bind policyKey", func(t *testing.T) {
		t.Parallel()
		rec, err := choreo.NewRecorder()
		if err != nil {
			t.Fatalf("NewRecorder: %v", err)
		}
		meta := map[string]string{
			messaging.MetaTraceID: "trace-err",
			messaging.MetaEventID: "evt-err-1",
		}
		boom := errors.New("policy failed")
		if err := trace.RunPolicy(context.Background(), rec, "billing", "FailPolicy", meta, func(context.Context) error {
			return boom
		}); !errors.Is(err, boom) {
			t.Fatalf("RunPolicy err = %v, want %v", err, boom)
		}
		var panicked any
		func() {
			defer func() { panicked = recover() }()
			if polErr := trace.RunPolicy(context.Background(), rec, "billing", "FailPolicy", meta, func(context.Context) error {
				panic("policy panic")
			}); polErr != nil {
				t.Errorf("unexpected error before panic: %v", polErr)
			}
		}()
		if panicked != "policy panic" {
			t.Fatalf("recovered = %v, want policy panic", panicked)
		}

		// Outbound & inbound contract errors and panics propagate as rejected.
		if err := trace.RunOutboundContract(context.Background(), rec, "orders", "c.v1", "Out ACL", func(context.Context) error {
			return boom
		}); !errors.Is(err, boom) {
			t.Fatalf("RunOutboundContract err = %v, want %v", err, boom)
		}
		if err := trace.RunInboundContract(context.Background(), rec, "billing", "c.v1", "In ACL", meta, func(context.Context) error {
			return boom
		}); !errors.Is(err, boom) {
			t.Fatalf("RunInboundContract err = %v, want %v", err, boom)
		}

		// policyKey must remain absent after error and panic.
		after := trace.ForMessageMetadata(context.Background(), rec, meta, trace.WithPolicy("billing", "FailPolicy"))
		if st, _ := choreo.TraceStateFromContext(after); st.CurrentStepID != "" {
			t.Fatalf("expected empty CurrentStepID for failed policy, got %q", st.CurrentStepID)
		}
		for _, n := range rec.RawNodes() {
			if n.Outcome != choreo.OutcomeRejected {
				t.Fatalf("expected rejected outcome for node %+v", n)
			}
		}
	})

	t.Run("choreo verify parity for RunPolicy and boundary spans", func(t *testing.T) {
		t.Parallel()
		const dsl = `
context orders {
  aggregate Order
  event OrderPlaced v1 { aggregate Order }
  actor Buyer { dispatches PlaceOrder }
  command PlaceOrder {
    aggregate Order
    emits OrderPlaced
  }
  external Mailer
  policy NotifyPolicy {
    on OrderPlaced {
      calls Mailer via "Mailer Outbound ACL"
    }
  }
}
scenario "place-order" {
  step orders.PlaceOrder by Buyer -> OrderPlaced
}
`
		ws, diags, err := spec.LoadOverlay(t.TempDir(), map[string][]byte{"orders.choreo": []byte(dsl)}, "orders.choreo")
		if err != nil || len(diags) > 0 {
			t.Fatalf("LoadString: err=%v diags=%+v", err, diags)
		}
		rec, err := choreo.NewRecorder()
		if err != nil {
			t.Fatalf("NewRecorder: %v", err)
		}
		cmdCtx := choreo.WithTraceState(context.Background(), choreo.TraceState{
			TraceID: "t-parity",
			FlowKey: "place-order",
		})
		var meta map[string]string
		err = rec.BoundedContext("orders").RunInStep(cmdCtx, &choreo.Step{
			Kind:  choreo.KindCommand,
			Name:  "PlaceOrder",
			Actor: "Buyer",
		}, func(stepCtx context.Context) error {
			inner := persistence.NewAdapter[sampleState, any](func(ctx context.Context, id string, decide func(sampleState) ([]any, error)) error {
				if _, dErr := decide(sampleState{id: id}); dErr != nil {
					return dErr
				}
				evCtx, ok := trace.StateEventContext(ctx, "OrderPlaced")
				if !ok {
					return errors.New("missing OrderPlaced context")
				}
				st, _ := choreo.TraceStateFromContext(evCtx)
				meta = map[string]string{
					messaging.MetaTraceID: st.TraceID,
					messaging.MetaEventID: st.CurrentStepID,
				}
				return nil
			})
			adapter, wErr := trace.WrapStateAdapter(
				rec,
				"orders",
				inner,
				trace.WithStateEventNamer(func(any) string { return "OrderPlaced" }),
				trace.WithStateEventMetadata(func(string, any) map[string]any { return map[string]any{"eventVersion": 1} }),
			)
			if wErr != nil {
				return wErr
			}
			return execViaHandler(stepCtx, adapter, "o-1", func(sampleState) ([]any, error) {
				return []any{sampleCreated{id: "o-1"}}, nil
			})
		})
		if err != nil {
			t.Fatalf("command flow: %v", err)
		}
		if err := trace.RunPolicy(context.Background(), rec, "orders", "NotifyPolicy", meta, func(polCtx context.Context) error {
			return trace.RunExternalCall(polCtx, rec, "orders", "Mailer", func(context.Context) error { return nil })
		}); err != nil {
			t.Fatalf("RunPolicy: %v", err)
		}
		snap, err := rec.Compile()
		if err != nil {
			t.Fatalf("Compile: %v", err)
		}
		rep, err := spec.Verify(ws, snap, spec.VerifyConfig{})
		if err != nil {
			t.Fatalf("spec.Verify: %v", err)
		}
		if !rep.OK {
			t.Fatalf("spec.Verify mismatches: %+v", rep.Mismatches)
		}
	})

	t.Run("concurrent RunOutboundContract RunInboundContract and RunPolicy under race", func(t *testing.T) {
		t.Parallel()
		rec, err := choreo.NewRecorder()
		if err != nil {
			t.Fatalf("NewRecorder: %v", err)
		}
		const workers = 12
		var wg sync.WaitGroup
		for i := range workers {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				meta := map[string]string{
					messaging.MetaTraceID: fmt.Sprintf("t-c-%d", idx),
					messaging.MetaEventID: fmt.Sprintf("e-c-%d", idx),
				}
				ctx := choreo.WithTraceState(context.Background(), choreo.TraceState{
					TraceID: meta[messaging.MetaTraceID],
				})
				if callErr := trace.RunOutboundContract(ctx, rec, "orders", "c.v1", "Out ACL", func(context.Context) error { return nil }); callErr != nil {
					t.Errorf("RunOutboundContract: %v", callErr)
				}
				if callErr := trace.RunInboundContract(ctx, rec, "billing", "c.v1", "In ACL", meta, func(context.Context) error { return nil }); callErr != nil {
					t.Errorf("RunInboundContract: %v", callErr)
				}
				if callErr := trace.RunPolicy(ctx, rec, "billing", "SyncPolicy", meta, func(context.Context) error { return nil }); callErr != nil {
					t.Errorf("RunPolicy: %v", callErr)
				}
			}(i)
		}
		wg.Wait()
		if got := len(rec.RawNodes()); got != workers*4 {
			t.Fatalf("got %d nodes, want %d", got, workers*4)
		}
	})
}
