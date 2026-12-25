package spec_test

import (
	"testing"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/choreo/spec"
)

func TestVerify_MatchProjectionNode_ExactAndUniqueFallback(t *testing.T) {
	t.Parallel()

	src := `context orders {
  event OrderPlaced v1

  command PlaceOrder {
    emits OrderPlaced
  }

  actor Customer {
    dispatches PlaceOrder
  }

  projection P1 {
    on OrderPlaced
    table "orders.shared"
  }

  projection P2 {
    on OrderPlaced
    table "orders.shared"
  }

  projection orders_shared {
    on OrderPlaced
    table "orders.other"
  }
}

scenario "place-order" {
  flow orders.PlaceOrder by Customer -> succeeded {
    reaches orders.OrderPlaced
  }
}
`
	f, diags := spec.ParseFile("shared_proj.choreo", []byte(src))
	if len(diags) > 0 {
		t.Fatalf("unexpected parse diagnostics: %+v", diags)
	}
	ws := spec.MergeFiles("", f)

	// Exact name matching resolves each projection even when projections share a ReadModel table.
	exactSnap, err := choreo.Canonicalize([]choreo.RawNode{
		{ID: "c1", TraceID: "t1", FlowKey: "place-order", Actor: "Customer", BC: "orders", Kind: choreo.KindCommand, Name: "PlaceOrder", Outcome: choreo.OutcomeSucceeded},
		{ID: "e1", ParentID: "c1", TraceID: "t1", FlowKey: "place-order", BC: "orders", Kind: choreo.KindEvent, Name: "OrderPlaced", Outcome: choreo.OutcomeSucceeded, Metadata: map[string]any{"eventVersion": 1}},
		{ID: "p1", ParentID: "e1", TraceID: "t1", FlowKey: "place-order", BC: "orders", Kind: choreo.KindProjection, Name: "P1", ReadModel: "orders.shared", Delivery: choreo.DeliveryInline, Outcome: choreo.OutcomeSucceeded},
		{ID: "p2", ParentID: "e1", TraceID: "t1", FlowKey: "place-order", BC: "orders", Kind: choreo.KindProjection, Name: "P2", ReadModel: "orders.shared", Delivery: choreo.DeliveryInline, Outcome: choreo.OutcomeSucceeded},
		{ID: "p3", ParentID: "e1", TraceID: "t1", FlowKey: "place-order", BC: "orders", Kind: choreo.KindProjection, Name: "orders_shared", ReadModel: "orders.other", Delivery: choreo.DeliveryInline, Outcome: choreo.OutcomeSucceeded},
	})
	if err != nil {
		t.Fatalf("Canonicalize exactSnap: %v", err)
	}
	for i := range 50 {
		rep, vErr := spec.Verify(ws, exactSnap, spec.VerifyConfig{})
		if vErr != nil {
			t.Fatalf("iter %d Verify(exactSnap): %v", i, vErr)
		}
		if !rep.OK {
			t.Fatalf("iter %d expected exact projection match to pass, got %+v", i, rep.Mismatches)
		}
	}

	// Ambiguous ReadModel fallback is rejected so an undeclared consumer cannot mask missing projections.
	fallbackSnap, err := choreo.Canonicalize([]choreo.RawNode{
		{ID: "c1", TraceID: "t1", FlowKey: "place-order", Actor: "Customer", BC: "orders", Kind: choreo.KindCommand, Name: "PlaceOrder", Outcome: choreo.OutcomeSucceeded},
		{ID: "e1", ParentID: "c1", TraceID: "t1", FlowKey: "place-order", BC: "orders", Kind: choreo.KindEvent, Name: "OrderPlaced", Outcome: choreo.OutcomeSucceeded, Metadata: map[string]any{"eventVersion": 1}},
		{ID: "p1", ParentID: "e1", TraceID: "t1", FlowKey: "place-order", BC: "orders", Kind: choreo.KindProjection, Name: "custom_consumer", ReadModel: "orders.shared", Delivery: choreo.DeliveryInline, Outcome: choreo.OutcomeSucceeded},
	})
	if err != nil {
		t.Fatalf("Canonicalize fallbackSnap: %v", err)
	}
	rep, vErr := spec.Verify(ws, fallbackSnap, spec.VerifyConfig{})
	if vErr != nil {
		t.Fatalf("Verify(fallbackSnap): %v", vErr)
	}
	var sawUndeclared, sawMissingP1, sawMissingP2 bool
	for _, mm := range rep.Mismatches {
		if mm.Kind == "undeclared-node" && mm.Element == "orders:projection:custom_consumer" {
			sawUndeclared = true
		}
		if mm.Kind == "missing-node" && mm.Element == "projection P1" {
			sawMissingP1 = true
		}
		if mm.Kind == "missing-node" && mm.Element == "projection P2" {
			sawMissingP2 = true
		}
	}
	if rep.OK || !sawUndeclared || !sawMissingP1 || !sawMissingP2 {
		t.Fatalf("expected ambiguous ReadModel fallback to report undeclared custom_consumer and missing P1/P2 (undeclared=%t missingP1=%t missingP2=%t): %+v", sawUndeclared, sawMissingP1, sawMissingP2, rep.Mismatches)
	}

	// Unique ReadModel table fallback succeeds when exactly one projection owns that table.
	uniqueSnap, err := choreo.Canonicalize([]choreo.RawNode{
		{ID: "c1", TraceID: "t1", FlowKey: "place-order", Actor: "Customer", BC: "orders", Kind: choreo.KindCommand, Name: "PlaceOrder", Outcome: choreo.OutcomeSucceeded},
		{ID: "e1", ParentID: "c1", TraceID: "t1", FlowKey: "place-order", BC: "orders", Kind: choreo.KindEvent, Name: "OrderPlaced", Outcome: choreo.OutcomeSucceeded, Metadata: map[string]any{"eventVersion": 1}},
		{ID: "p1", ParentID: "e1", TraceID: "t1", FlowKey: "place-order", BC: "orders", Kind: choreo.KindProjection, Name: "P1", ReadModel: "orders.shared", Delivery: choreo.DeliveryInline, Outcome: choreo.OutcomeSucceeded},
		{ID: "p2", ParentID: "e1", TraceID: "t1", FlowKey: "place-order", BC: "orders", Kind: choreo.KindProjection, Name: "P2", ReadModel: "orders.shared", Delivery: choreo.DeliveryInline, Outcome: choreo.OutcomeSucceeded},
		{ID: "p3", ParentID: "e1", TraceID: "t1", FlowKey: "place-order", BC: "orders", Kind: choreo.KindProjection, Name: "other_consumer", ReadModel: "orders.other", Delivery: choreo.DeliveryInline, Outcome: choreo.OutcomeSucceeded},
	})
	if err != nil {
		t.Fatalf("Canonicalize uniqueSnap: %v", err)
	}
	uniqueRep, vErr := spec.Verify(ws, uniqueSnap, spec.VerifyConfig{})
	if vErr != nil {
		t.Fatalf("Verify(uniqueSnap): %v", vErr)
	}
	if !uniqueRep.OK {
		t.Fatalf("expected unique ReadModel fallback to pass, got %+v", uniqueRep.Mismatches)
	}
}
