package spec_test

import (
	"testing"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/choreo/spec"
)

func TestVerify_MatchProjectionNode_ExactAndDeterministicFallback(t *testing.T) {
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

	// Exact name matching beats shared ReadModel table and normalized table fallback across repeated runs.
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

	// Ambiguous ReadModel fallback selects the lexicographically first projection key deterministically.
	fallbackSnap, err := choreo.Canonicalize([]choreo.RawNode{
		{ID: "c1", TraceID: "t1", FlowKey: "place-order", Actor: "Customer", BC: "orders", Kind: choreo.KindCommand, Name: "PlaceOrder", Outcome: choreo.OutcomeSucceeded},
		{ID: "e1", ParentID: "c1", TraceID: "t1", FlowKey: "place-order", BC: "orders", Kind: choreo.KindEvent, Name: "OrderPlaced", Outcome: choreo.OutcomeSucceeded},
		{ID: "p1", ParentID: "e1", TraceID: "t1", FlowKey: "place-order", BC: "orders", Kind: choreo.KindProjection, Name: "custom_consumer", ReadModel: "orders.shared", Outcome: choreo.OutcomeSucceeded},
	})
	if err != nil {
		t.Fatalf("Canonicalize fallbackSnap: %v", err)
	}
	for i := range 50 {
		rep, vErr := spec.Verify(ws, fallbackSnap, spec.VerifyConfig{})
		if vErr != nil {
			t.Fatalf("iter %d Verify(fallbackSnap): %v", i, vErr)
		}
		var sawMissingP1, sawMissingP2 bool
		for _, mm := range rep.Mismatches {
			if mm.Kind == "missing-node" && mm.Element == "projection P1" {
				sawMissingP1 = true
			}
			if mm.Kind == "missing-node" && mm.Element == "projection P2" {
				sawMissingP2 = true
			}
		}
		if sawMissingP1 || !sawMissingP2 {
			t.Fatalf("iter %d expected fallback to deterministically match P1 (missingP1=%t missingP2=%t): %+v", i, sawMissingP1, sawMissingP2, rep.Mismatches)
		}
	}
}
