package spec_test

import (
	"testing"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/choreo/spec"
)

func TestVerify_MatchProjectionNode_ExactOnly(t *testing.T) {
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

  projection UniqueView {
    on OrderPlaced
    table "orders.other"
  }
}

scenario "place-order" {
  step orders.PlaceOrder by Customer
}
`
	f, diags := spec.ParseFile("shared_proj.choreo", []byte(src))
	if len(diags) > 0 {
		t.Fatalf("unexpected parse diagnostics: %+v", diags)
	}
	ws := spec.MergeFiles("", f)

	// Exact name matching resolves each declared projection even when projections share a ReadModel table.
	exactSnap, err := choreo.Canonicalize([]choreo.RawNode{
		{ID: "c1", TraceID: "t1", FlowKey: "place-order", Actor: "Customer", BC: "orders", Kind: choreo.KindCommand, Name: "PlaceOrder", Outcome: choreo.OutcomeSucceeded},
		{ID: "e1", ParentID: "c1", TraceID: "t1", FlowKey: "place-order", BC: "orders", Kind: choreo.KindEvent, Name: "OrderPlaced", Outcome: choreo.OutcomeSucceeded, Metadata: map[string]any{"eventVersion": 1}},
		{ID: "p1", ParentID: "e1", TraceID: "t1", FlowKey: "place-order", BC: "orders", Kind: choreo.KindProjection, Name: "P1", ReadModel: "orders.shared", Delivery: choreo.DeliveryInline, Outcome: choreo.OutcomeSucceeded},
		{ID: "p2", ParentID: "e1", TraceID: "t1", FlowKey: "place-order", BC: "orders", Kind: choreo.KindProjection, Name: "P2", ReadModel: "orders.shared", Delivery: choreo.DeliveryInline, Outcome: choreo.OutcomeSucceeded},
		{ID: "p3", ParentID: "e1", TraceID: "t1", FlowKey: "place-order", BC: "orders", Kind: choreo.KindProjection, Name: "UniqueView", ReadModel: "orders.other", Delivery: choreo.DeliveryInline, Outcome: choreo.OutcomeSucceeded},
	})
	if err != nil {
		t.Fatalf("Canonicalize exactSnap: %v", err)
	}
	rep, vErr := spec.Verify(ws, exactSnap, spec.VerifyConfig{})
	if vErr != nil {
		t.Fatalf("Verify(exactSnap): %v", vErr)
	}
	if !rep.OK {
		t.Fatalf("expected exact projection match to pass, got %+v", rep.Mismatches)
	}

	mismatchCases := []struct {
		name            string
		replaceP3       choreo.RawNode
		wantUndeclared  string
		wantMissingNode string
	}{
		{
			name:            "bc_prefixed_name",
			replaceP3:       choreo.RawNode{ID: "p3", ParentID: "e1", TraceID: "t1", FlowKey: "place-order", BC: "orders", Kind: choreo.KindProjection, Name: "orders.UniqueView", ReadModel: "orders.other", Delivery: choreo.DeliveryInline, Outcome: choreo.OutcomeSucceeded},
			wantUndeclared:  "orders:projection:orders.UniqueView",
			wantMissingNode: "projection UniqueView",
		},
		{
			name:            "readmodel_projection_name",
			replaceP3:       choreo.RawNode{ID: "p3", ParentID: "e1", TraceID: "t1", FlowKey: "place-order", BC: "orders", Kind: choreo.KindProjection, Name: "renamed_consumer", ReadModel: "UniqueView", Delivery: choreo.DeliveryInline, Outcome: choreo.OutcomeSucceeded},
			wantUndeclared:  "orders:projection:renamed_consumer",
			wantMissingNode: "projection UniqueView",
		},
		{
			name:            "unique_readmodel_table",
			replaceP3:       choreo.RawNode{ID: "p3", ParentID: "e1", TraceID: "t1", FlowKey: "place-order", BC: "orders", Kind: choreo.KindProjection, Name: "other_consumer", ReadModel: "orders.other", Delivery: choreo.DeliveryInline, Outcome: choreo.OutcomeSucceeded},
			wantUndeclared:  "orders:projection:other_consumer",
			wantMissingNode: "projection UniqueView",
		},
		{
			name:            "underscore_normalized_table",
			replaceP3:       choreo.RawNode{ID: "p3", ParentID: "e1", TraceID: "t1", FlowKey: "place-order", BC: "orders", Kind: choreo.KindProjection, Name: "orders_other", ReadModel: "orders.other", Delivery: choreo.DeliveryInline, Outcome: choreo.OutcomeSucceeded},
			wantUndeclared:  "orders:projection:orders_other",
			wantMissingNode: "projection UniqueView",
		},
		{
			name:            "wrong_bc_exact_name",
			replaceP3:       choreo.RawNode{ID: "p3", ParentID: "e1", TraceID: "t1", FlowKey: "place-order", BC: "billing", Kind: choreo.KindProjection, Name: "UniqueView", ReadModel: "orders.other", Delivery: choreo.DeliveryInline, Outcome: choreo.OutcomeSucceeded},
			wantUndeclared:  "billing:projection:UniqueView",
			wantMissingNode: "projection UniqueView",
		},
	}

	for _, tc := range mismatchCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			snap, err := choreo.Canonicalize([]choreo.RawNode{
				{ID: "c1", TraceID: "t1", FlowKey: "place-order", Actor: "Customer", BC: "orders", Kind: choreo.KindCommand, Name: "PlaceOrder", Outcome: choreo.OutcomeSucceeded},
				{ID: "e1", ParentID: "c1", TraceID: "t1", FlowKey: "place-order", BC: "orders", Kind: choreo.KindEvent, Name: "OrderPlaced", Outcome: choreo.OutcomeSucceeded, Metadata: map[string]any{"eventVersion": 1}},
				{ID: "p1", ParentID: "e1", TraceID: "t1", FlowKey: "place-order", BC: "orders", Kind: choreo.KindProjection, Name: "P1", ReadModel: "orders.shared", Delivery: choreo.DeliveryInline, Outcome: choreo.OutcomeSucceeded},
				{ID: "p2", ParentID: "e1", TraceID: "t1", FlowKey: "place-order", BC: "orders", Kind: choreo.KindProjection, Name: "P2", ReadModel: "orders.shared", Delivery: choreo.DeliveryInline, Outcome: choreo.OutcomeSucceeded},
				tc.replaceP3,
			})
			if err != nil {
				t.Fatalf("Canonicalize(%s): %v", tc.name, err)
			}
			gotRep, gotErr := spec.Verify(ws, snap, spec.VerifyConfig{})
			if gotErr != nil {
				t.Fatalf("Verify(%s): %v", tc.name, gotErr)
			}
			if gotRep.OK {
				t.Fatalf("expected %s to fail verification", tc.name)
			}
			var sawUndeclared, sawMissing bool
			for _, mm := range gotRep.Mismatches {
				if mm.Kind == "undeclared-node" && mm.Element == tc.wantUndeclared {
					sawUndeclared = true
				}
				if mm.Kind == "missing-node" && mm.Element == tc.wantMissingNode {
					sawMissing = true
				}
			}
			if !sawUndeclared || !sawMissing {
				t.Fatalf("expected undeclared-node %q and missing-node %q (undeclared=%t missing=%t): %+v", tc.wantUndeclared, tc.wantMissingNode, sawUndeclared, sawMissing, gotRep.Mismatches)
			}
		})
	}

	t.Run("ambiguous_readmodel_table", func(t *testing.T) {
		t.Parallel()
		snap, err := choreo.Canonicalize([]choreo.RawNode{
			{ID: "c1", TraceID: "t1", FlowKey: "place-order", Actor: "Customer", BC: "orders", Kind: choreo.KindCommand, Name: "PlaceOrder", Outcome: choreo.OutcomeSucceeded},
			{ID: "e1", ParentID: "c1", TraceID: "t1", FlowKey: "place-order", BC: "orders", Kind: choreo.KindEvent, Name: "OrderPlaced", Outcome: choreo.OutcomeSucceeded, Metadata: map[string]any{"eventVersion": 1}},
			{ID: "p1", ParentID: "e1", TraceID: "t1", FlowKey: "place-order", BC: "orders", Kind: choreo.KindProjection, Name: "custom_consumer", ReadModel: "orders.shared", Delivery: choreo.DeliveryInline, Outcome: choreo.OutcomeSucceeded},
			{ID: "p3", ParentID: "e1", TraceID: "t1", FlowKey: "place-order", BC: "orders", Kind: choreo.KindProjection, Name: "UniqueView", ReadModel: "orders.other", Delivery: choreo.DeliveryInline, Outcome: choreo.OutcomeSucceeded},
		})
		if err != nil {
			t.Fatalf("Canonicalize ambiguous: %v", err)
		}
		gotRep, gotErr := spec.Verify(ws, snap, spec.VerifyConfig{})
		if gotErr != nil {
			t.Fatalf("Verify ambiguous: %v", gotErr)
		}
		var sawUndeclared, sawMissingP1, sawMissingP2 bool
		for _, mm := range gotRep.Mismatches {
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
		if gotRep.OK || !sawUndeclared || !sawMissingP1 || !sawMissingP2 {
			t.Fatalf("expected undeclared custom_consumer and missing P1/P2 (undeclared=%t missingP1=%t missingP2=%t): %+v", sawUndeclared, sawMissingP1, sawMissingP2, gotRep.Mismatches)
		}
	})
}
