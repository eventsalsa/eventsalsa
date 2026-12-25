package spec_test

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/choreo/spec"
)

func hasVerifyMismatch(rep *spec.VerifyReport, kind, elemSub, detailSub string) bool {
	for _, mm := range rep.Mismatches {
		if mm.Kind == kind &&
			(elemSub == "" || strings.Contains(mm.Element, elemSub)) &&
			(detailSub == "" || strings.Contains(mm.Detail, detailSub)) {
			return true
		}
	}
	return false
}

func TestVerify_PolicyOnlyCommandWithIncomingEdgeOnly(t *testing.T) {
	t.Parallel()

	src := `context orders {
  event Started v1
  event Finished v1

  command Start { emits Started }
  command FollowUp { emits Finished }

  actor Operator { dispatches Start }

  policy FollowUpPolicy {
    on Started {
      dispatches FollowUp
    }
  }
}

scenario "edge-only-followup" {
  flow orders.Start by Operator -> succeeded {
    reaches orders.Started, orders.Finished
  }
}
`
	ws := loadWorkspaceFromSource(t, "edge_only_followup.choreo", src)

	t.Run("incoming_edge_without_parent_id_reports_parent_edge_mismatch", func(t *testing.T) {
		t.Parallel()
		snap := &choreo.Snapshot{
			Version: choreo.SnapshotVersion,
			Nodes: []choreo.Node{
				{ID: "c1", TraceID: "t1", FlowKey: "edge-only-followup", Actor: "Operator", BC: "orders", Kind: choreo.KindCommand, Name: "Start", Outcome: choreo.OutcomeSucceeded},
				{ID: "e1", ParentID: "c1", TraceID: "t1", FlowKey: "edge-only-followup", BC: "orders", Kind: choreo.KindEvent, Name: "Started", Outcome: choreo.OutcomeSucceeded},
				{ID: "p1", ParentID: "e1", TraceID: "t1", FlowKey: "edge-only-followup", BC: "orders", Kind: choreo.KindPolicy, Name: "FollowUpPolicy", Outcome: choreo.OutcomeSucceeded},
				{ID: "c2", TraceID: "t1", FlowKey: "edge-only-followup", BC: "orders", Kind: choreo.KindCommand, Name: "FollowUp", Outcome: choreo.OutcomeSucceeded},
				{ID: "e2", ParentID: "c2", TraceID: "t1", FlowKey: "edge-only-followup", BC: "orders", Kind: choreo.KindEvent, Name: "Finished", Outcome: choreo.OutcomeSucceeded},
			},
			Edges: []choreo.Edge{
				{From: "c1", To: "e1", TraceID: "t1"},
				{From: "e1", To: "p1", TraceID: "t1"},
				{From: "p1", To: "c2", TraceID: "t1"},
				{From: "c2", To: "e2", TraceID: "t1"},
			},
			Flows: []choreo.Flow{
				{TraceID: "t1", AnchorNodeID: "c1", FlowKey: "edge-only-followup", Actor: "Operator", BC: "orders", Kind: choreo.KindCommand, Name: "Start", Outcome: choreo.OutcomeSucceeded, NodeCount: 5},
			},
		}
		rep, err := spec.Verify(ws, snap, spec.VerifyConfig{})
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		if rep.OK || !hasVerifyMismatch(rep, "parent-edge-mismatch", "FollowUp", `disagrees with node parentID ""`) {
			t.Fatalf("expected parent-edge-mismatch for FollowUp with incoming edge and empty parentID, got %+v", rep.Mismatches)
		}
		if hasVerifyMismatch(rep, "undeclared-node", "FollowUp", "") {
			t.Fatalf("expected valid incoming edge to keep FollowUp classified as downstream command, got %+v", rep.Mismatches)
		}
	})

	t.Run("root_policy_only_command_without_incoming_edge_fails", func(t *testing.T) {
		t.Parallel()
		snap := &choreo.Snapshot{
			Version: choreo.SnapshotVersion,
			Nodes: []choreo.Node{
				{ID: "c2", TraceID: "t1", FlowKey: "edge-only-followup", BC: "orders", Kind: choreo.KindCommand, Name: "FollowUp", Outcome: choreo.OutcomeSucceeded},
			},
		}
		rep, err := spec.Verify(ws, snap, spec.VerifyConfig{AllowUnexercised: true})
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		if rep.OK || !hasVerifyMismatch(rep, "undeclared-node", "FollowUp", "") {
			t.Fatalf("expected undeclared-node for unlinked root FollowUp, got %+v", rep.Mismatches)
		}
	})
}

func TestVerify_CommandUnderContractOrBareInboundACLRoot(t *testing.T) {
	t.Parallel()

	src := `context orders {
  contract orders.integration.placed.v1
  event OrderPlaced v1
  event Done v1

  command PlaceOrder { emits OrderPlaced }
  command FollowUp { emits Done }

  actor Operator { dispatches PlaceOrder }
  external Stripe { dispatches PlaceOrder via "Stripe Order ACL" }

  on OrderPlaced {
    publishes orders.integration.placed.v1 via "OrderPlaced Outbound ACL"
  }

  policy PlacedPolicy {
    on contract orders.integration.placed.v1 via "OrderPlaced Inbound ACL" {
      dispatches FollowUp
    }
  }
}

scenario "place" {
  flow orders.PlaceOrder by Operator -> succeeded {
    reaches orders.OrderPlaced
    publishes orders.integration.placed.v1
  }
}
`
	ws := loadWorkspaceFromSource(t, "contract_acl_root.choreo", src)

	t.Run("contract_acl_root_with_policy_only_command_is_not_entry", func(t *testing.T) {
		t.Parallel()
		snap := &choreo.Snapshot{
			Version: choreo.SnapshotVersion,
			Nodes: []choreo.Node{
				{ID: "in1", TraceID: "t1", BC: "orders", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryInboundACL, Name: "Placed Inbound ACL", Contract: "orders.integration.placed.v1", Outcome: choreo.OutcomeSucceeded},
				{ID: "c2", ParentID: "in1", TraceID: "t1", BC: "orders", Kind: choreo.KindCommand, Name: "FollowUp", Outcome: choreo.OutcomeSucceeded},
			},
			Edges: []choreo.Edge{
				{From: "in1", To: "c2", TraceID: "t1"},
			},
		}
		rep, err := spec.Verify(ws, snap, spec.VerifyConfig{AllowUnexercised: true})
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		if hasVerifyMismatch(rep, "undeclared-node", "FollowUp", "") {
			t.Fatalf("expected FollowUp under contract ACL root to match as downstream command, got %+v", rep.Mismatches)
		}
		if !hasVerifyMismatch(rep, "undeclared-edge", "FollowUp", "") {
			t.Fatalf("expected undeclared-edge for contract ACL directly to FollowUp, got %+v", rep.Mismatches)
		}
	})

	t.Run("contract_acl_root_cannot_act_as_external_entry_for_entry_only_command", func(t *testing.T) {
		t.Parallel()
		snap := &choreo.Snapshot{
			Version: choreo.SnapshotVersion,
			Nodes: []choreo.Node{
				{ID: "in1", TraceID: "t1", BC: "orders", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryInboundACL, Name: "Placed Inbound ACL", Contract: "orders.integration.placed.v1", External: "Stripe", Outcome: choreo.OutcomeSucceeded},
				{ID: "c1", ParentID: "in1", TraceID: "t1", BC: "orders", Kind: choreo.KindCommand, Name: "PlaceOrder", Outcome: choreo.OutcomeSucceeded},
			},
			Edges: []choreo.Edge{
				{From: "in1", To: "c1", TraceID: "t1"},
			},
		}
		rep, err := spec.Verify(ws, snap, spec.VerifyConfig{AllowUnexercised: true})
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		if rep.OK || !hasVerifyMismatch(rep, "undeclared-node", "PlaceOrder", "") {
			t.Fatalf("expected undeclared-node for entry-only PlaceOrder under contract ACL root, got %+v", rep.Mismatches)
		}
	})

	t.Run("bare_inbound_acl_root_without_external_is_not_entry", func(t *testing.T) {
		t.Parallel()
		snap := &choreo.Snapshot{
			Version: choreo.SnapshotVersion,
			Nodes: []choreo.Node{
				{ID: "in1", TraceID: "t1", BC: "orders", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryInboundACL, Name: "Bare Inbound ACL", Outcome: choreo.OutcomeSucceeded},
				{ID: "c1", ParentID: "in1", TraceID: "t1", Actor: "Operator", BC: "orders", Kind: choreo.KindCommand, Name: "PlaceOrder", Outcome: choreo.OutcomeSucceeded},
			},
			Edges: []choreo.Edge{
				{From: "in1", To: "c1", TraceID: "t1"},
			},
		}
		rep, err := spec.Verify(ws, snap, spec.VerifyConfig{AllowUnexercised: true})
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		if rep.OK || !hasVerifyMismatch(rep, "undeclared-node", "PlaceOrder", "") {
			t.Fatalf("expected undeclared-node for entry-only PlaceOrder under bare inbound ACL root, got %+v", rep.Mismatches)
		}
	})
}

func TestVerify_ScenarioExternalAnchorMatching(t *testing.T) {
	t.Parallel()

	src := `context payments {
  event PaymentCaptured v1

  command HandleWebhook {
    emits PaymentCaptured
  }

  actor Customer {
    dispatches HandleWebhook
  }

  external Stripe {
    dispatches HandleWebhook via "Stripe Webhook ACL"
  }
}

scenario "stripe-webhook" {
  flow payments.HandleWebhook from Stripe -> succeeded {
    reaches payments.PaymentCaptured
  }
}
`
	ws := loadWorkspaceFromSource(t, "external_anchor.choreo", src)

	t.Run("dropped_external_parent_with_inbound_acl_external_passes", func(t *testing.T) {
		t.Parallel()
		snap := &choreo.Snapshot{
			Version: choreo.SnapshotVersion,
			Nodes: []choreo.Node{
				{ID: "in1", TraceID: "t1", FlowKey: "stripe-webhook", BC: "payments", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryInboundACL, Name: "Stripe Webhook ACL", External: "Stripe", Outcome: choreo.OutcomeSucceeded},
				{ID: "c1", ParentID: "in1", TraceID: "t1", FlowKey: "stripe-webhook", BC: "payments", Kind: choreo.KindCommand, Name: "HandleWebhook", Outcome: choreo.OutcomeSucceeded},
				{ID: "e1", ParentID: "c1", TraceID: "t1", FlowKey: "stripe-webhook", BC: "payments", Kind: choreo.KindEvent, Name: "PaymentCaptured", Outcome: choreo.OutcomeSucceeded, Metadata: map[string]any{"eventVersion": 1}},
			},
			Edges: []choreo.Edge{
				{From: "in1", To: "c1", TraceID: "t1"},
				{From: "c1", To: "e1", TraceID: "t1"},
			},
			Flows: []choreo.Flow{
				{TraceID: "t1", AnchorNodeID: "c1", FlowKey: "stripe-webhook", BC: "payments", Kind: choreo.KindCommand, Name: "HandleWebhook", Outcome: choreo.OutcomeSucceeded, NodeCount: 3},
			},
		}
		rep, err := spec.Verify(ws, snap, spec.VerifyConfig{AllowUnexercised: true})
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		if !rep.OK {
			t.Fatalf("expected dropped external parent with inACL.External=Stripe to pass, got %+v", rep.Mismatches)
		}
	})

	t.Run("external_parent_with_empty_inbound_acl_external_matches_anchor", func(t *testing.T) {
		t.Parallel()
		snap := &choreo.Snapshot{
			Version: choreo.SnapshotVersion,
			Nodes: []choreo.Node{
				{ID: "ext1", TraceID: "t1", FlowKey: "stripe-webhook", Kind: choreo.KindExternal, Name: "Stripe", Outcome: choreo.OutcomeSucceeded},
				{ID: "in1", ParentID: "ext1", TraceID: "t1", FlowKey: "stripe-webhook", BC: "payments", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryInboundACL, Name: "Stripe Webhook ACL", Outcome: choreo.OutcomeSucceeded},
				{ID: "c1", ParentID: "in1", TraceID: "t1", FlowKey: "stripe-webhook", BC: "payments", Kind: choreo.KindCommand, Name: "HandleWebhook", Outcome: choreo.OutcomeSucceeded},
				{ID: "e1", ParentID: "c1", TraceID: "t1", FlowKey: "stripe-webhook", BC: "payments", Kind: choreo.KindEvent, Name: "PaymentCaptured", Outcome: choreo.OutcomeSucceeded},
			},
			Edges: []choreo.Edge{
				{From: "ext1", To: "in1", TraceID: "t1"},
				{From: "in1", To: "c1", TraceID: "t1"},
				{From: "c1", To: "e1", TraceID: "t1"},
			},
			Flows: []choreo.Flow{
				{TraceID: "t1", AnchorNodeID: "c1", FlowKey: "stripe-webhook", BC: "payments", Kind: choreo.KindCommand, Name: "HandleWebhook", Outcome: choreo.OutcomeSucceeded, NodeCount: 4},
			},
		}
		rep, err := spec.Verify(ws, snap, spec.VerifyConfig{AllowUnexercised: true})
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		if hasVerifyMismatch(rep, "scenario-mismatch", "", "") ||
			hasVerifyMismatch(rep, "external-mismatch", "", "") ||
			hasVerifyMismatch(rep, "undeclared-node", "HandleWebhook", "") {
			t.Fatalf("expected HandleWebhook to resolve external Stripe via ancestor KindExternal, got %+v", rep.Mismatches)
		}
	})

	t.Run("unrelated_external_acl_in_same_trace_fails", func(t *testing.T) {
		t.Parallel()
		snap := &choreo.Snapshot{
			Version: choreo.SnapshotVersion,
			Nodes: []choreo.Node{
				{ID: "c1", TraceID: "t1", FlowKey: "stripe-webhook", Actor: "Customer", BC: "payments", Kind: choreo.KindCommand, Name: "HandleWebhook", Outcome: choreo.OutcomeSucceeded},
				{ID: "e1", ParentID: "c1", TraceID: "t1", FlowKey: "stripe-webhook", BC: "payments", Kind: choreo.KindEvent, Name: "PaymentCaptured", Outcome: choreo.OutcomeSucceeded},
				{ID: "ext1", TraceID: "t1", FlowKey: "stripe-webhook", Kind: choreo.KindExternal, Name: "Stripe", Outcome: choreo.OutcomeSucceeded},
				{ID: "in1", ParentID: "ext1", TraceID: "t1", FlowKey: "stripe-webhook", BC: "payments", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryInboundACL, Name: "Stripe Webhook ACL", External: "Stripe", Outcome: choreo.OutcomeSucceeded},
			},
			Edges: []choreo.Edge{
				{From: "c1", To: "e1", TraceID: "t1"},
				{From: "ext1", To: "in1", TraceID: "t1"},
			},
			Flows: []choreo.Flow{
				{TraceID: "t1", AnchorNodeID: "c1", FlowKey: "stripe-webhook", Actor: "Customer", BC: "payments", Kind: choreo.KindCommand, Name: "HandleWebhook", Outcome: choreo.OutcomeSucceeded, NodeCount: 4},
			},
		}
		rep, err := spec.Verify(ws, snap, spec.VerifyConfig{AllowUnexercised: true})
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		if rep.OK || !hasVerifyMismatch(rep, "scenario-mismatch", "from Stripe", "") {
			t.Fatalf("expected scenario-mismatch for unrelated Stripe->inACL in same trace, got %+v", rep.Mismatches)
		}
	})

	t.Run("unrelated_external_command_in_same_trace_fails", func(t *testing.T) {
		t.Parallel()
		snap := &choreo.Snapshot{
			Version: choreo.SnapshotVersion,
			Nodes: []choreo.Node{
				{ID: "c1", TraceID: "t1", FlowKey: "stripe-webhook", Actor: "Customer", BC: "payments", Kind: choreo.KindCommand, Name: "HandleWebhook", Outcome: choreo.OutcomeSucceeded},
				{ID: "e1", ParentID: "c1", TraceID: "t1", FlowKey: "stripe-webhook", BC: "payments", Kind: choreo.KindEvent, Name: "PaymentCaptured", Outcome: choreo.OutcomeSucceeded},
				{ID: "ext1", TraceID: "t1", FlowKey: "stripe-webhook", Kind: choreo.KindExternal, Name: "Stripe", Outcome: choreo.OutcomeSucceeded},
				{ID: "in1", ParentID: "ext1", TraceID: "t1", FlowKey: "stripe-webhook", BC: "payments", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryInboundACL, Name: "Stripe Webhook ACL", External: "Stripe", Outcome: choreo.OutcomeSucceeded},
				{ID: "c2", ParentID: "in1", TraceID: "t1", FlowKey: "stripe-webhook", External: "Stripe", BC: "payments", Kind: choreo.KindCommand, Name: "HandleWebhook", Outcome: choreo.OutcomeSucceeded},
			},
			Edges: []choreo.Edge{
				{From: "c1", To: "e1", TraceID: "t1"},
				{From: "ext1", To: "in1", TraceID: "t1"},
				{From: "in1", To: "c2", TraceID: "t1"},
			},
			Flows: []choreo.Flow{
				{TraceID: "t1", AnchorNodeID: "c1", FlowKey: "stripe-webhook", Actor: "Customer", BC: "payments", Kind: choreo.KindCommand, Name: "HandleWebhook", Outcome: choreo.OutcomeSucceeded, NodeCount: 5},
			},
		}
		rep, err := spec.Verify(ws, snap, spec.VerifyConfig{AllowUnexercised: true})
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		if rep.OK || !hasVerifyMismatch(rep, "scenario-mismatch", "from Stripe", "") {
			t.Fatalf("expected scenario-mismatch when only a non-anchor command has Stripe external, got %+v", rep.Mismatches)
		}
	})

	t.Run("contract_acl_with_external_field_fails_from_external", func(t *testing.T) {
		t.Parallel()
		snap := &choreo.Snapshot{
			Version: choreo.SnapshotVersion,
			Nodes: []choreo.Node{
				{ID: "in1", TraceID: "t1", FlowKey: "stripe-webhook", BC: "payments", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryInboundACL, Name: "Contract ACL", Contract: "payments.integration.charge.v1", External: "Stripe", Outcome: choreo.OutcomeSucceeded},
				{ID: "c1", ParentID: "in1", TraceID: "t1", FlowKey: "stripe-webhook", BC: "payments", Kind: choreo.KindCommand, Name: "HandleWebhook", Outcome: choreo.OutcomeSucceeded},
				{ID: "e1", ParentID: "c1", TraceID: "t1", FlowKey: "stripe-webhook", BC: "payments", Kind: choreo.KindEvent, Name: "PaymentCaptured", Outcome: choreo.OutcomeSucceeded},
			},
			Edges: []choreo.Edge{
				{From: "in1", To: "c1", TraceID: "t1"},
				{From: "c1", To: "e1", TraceID: "t1"},
			},
			Flows: []choreo.Flow{
				{TraceID: "t1", AnchorNodeID: "c1", FlowKey: "stripe-webhook", BC: "payments", Kind: choreo.KindCommand, Name: "HandleWebhook", Outcome: choreo.OutcomeSucceeded, NodeCount: 3},
			},
		}
		rep, err := spec.Verify(ws, snap, spec.VerifyConfig{AllowUnexercised: true})
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		if rep.OK || !hasVerifyMismatch(rep, "scenario-mismatch", "from Stripe", "") {
			t.Fatalf("expected scenario-mismatch when anchor parent is a contract inbound ACL, got %+v", rep.Mismatches)
		}
	})

	t.Run("empty_anchor_node_id_fails_from_external", func(t *testing.T) {
		t.Parallel()
		snap := &choreo.Snapshot{
			Version: choreo.SnapshotVersion,
			Nodes: []choreo.Node{
				{ID: "ext1", TraceID: "t1", FlowKey: "stripe-webhook", Kind: choreo.KindExternal, Name: "Stripe", Outcome: choreo.OutcomeSucceeded},
				{ID: "in1", ParentID: "ext1", TraceID: "t1", FlowKey: "stripe-webhook", BC: "payments", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryInboundACL, Name: "Stripe Webhook ACL", External: "Stripe", Outcome: choreo.OutcomeSucceeded},
				{ID: "c1", ParentID: "in1", TraceID: "t1", FlowKey: "stripe-webhook", External: "Stripe", BC: "payments", Kind: choreo.KindCommand, Name: "HandleWebhook", Outcome: choreo.OutcomeSucceeded},
				{ID: "e1", ParentID: "c1", TraceID: "t1", FlowKey: "stripe-webhook", BC: "payments", Kind: choreo.KindEvent, Name: "PaymentCaptured", Outcome: choreo.OutcomeSucceeded},
			},
			Edges: []choreo.Edge{
				{From: "ext1", To: "in1", TraceID: "t1"},
				{From: "in1", To: "c1", TraceID: "t1"},
				{From: "c1", To: "e1", TraceID: "t1"},
			},
			Flows: []choreo.Flow{
				{TraceID: "t1", AnchorNodeID: "", FlowKey: "stripe-webhook", BC: "payments", Kind: choreo.KindCommand, Name: "HandleWebhook", Outcome: choreo.OutcomeSucceeded, NodeCount: 4},
			},
		}
		rep, err := spec.Verify(ws, snap, spec.VerifyConfig{AllowUnexercised: true})
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		if rep.OK || !hasVerifyMismatch(rep, "scenario-mismatch", "from Stripe", "") {
			t.Fatalf("expected scenario-mismatch when AnchorNodeID is empty, got %+v", rep.Mismatches)
		}
	})
}

func TestVerify_EventVersionValidation(t *testing.T) {
	t.Parallel()

	src := `context orders {
  event OrderPlaced v1
  command PlaceOrder { emits OrderPlaced }
  actor Customer { dispatches PlaceOrder }
}

scenario "place" {
  flow orders.PlaceOrder by Customer -> succeeded {
    reaches orders.OrderPlaced
  }
}
`
	ws := loadWorkspaceFromSource(t, "event_version.choreo", src)

	cases := []struct {
		name       string
		version    any
		wantOK     bool
		wantDetail string
	}{
		{name: "int_1", version: 1, wantOK: true},
		{name: "int64_1", version: int64(1), wantOK: true},
		{name: "float_exact_1", version: float64(1.0), wantOK: true},
		{name: "string_1", version: "1", wantOK: true},
		{name: "float_fractional_1_5", version: float64(1.5), wantOK: false, wantDetail: "invalid eventVersion"},
		{name: "float_fractional_neg_1_5", version: float64(-1.5), wantOK: false, wantDetail: "invalid eventVersion"},
		{name: "float_nan", version: math.NaN(), wantOK: false, wantDetail: "invalid eventVersion"},
		{name: "float_pos_inf", version: math.Inf(1), wantOK: false, wantDetail: "invalid eventVersion"},
		{name: "float_neg_inf", version: math.Inf(-1), wantOK: false, wantDetail: "invalid eventVersion"},
		{name: "float_max_int_rounds_out_of_range", version: float64(math.MaxInt), wantOK: false, wantDetail: "invalid eventVersion"},
		{name: "float_below_min_int", version: math.Nextafter(float64(math.MinInt), math.Inf(-1)), wantOK: false, wantDetail: "invalid eventVersion"},
		{name: "float_min_int_valid_int_wrong_ver", version: float64(math.MinInt), wantOK: false, wantDetail: fmt.Sprintf("version v%d", math.MinInt)},
		{name: "float_exact_2", version: float64(2.0), wantOK: false, wantDetail: "version v2"},
		{name: "string_fractional", version: "1.5", wantOK: false, wantDetail: "invalid eventVersion"},
		{name: "bool_invalid", version: true, wantOK: false, wantDetail: "invalid eventVersion"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			snap := &choreo.Snapshot{
				Version: choreo.SnapshotVersion,
				Nodes: []choreo.Node{
					{ID: "c1", TraceID: "t1", FlowKey: "place", Actor: "Customer", BC: "orders", Kind: choreo.KindCommand, Name: "PlaceOrder", Outcome: choreo.OutcomeSucceeded},
					{
						ID:       "e1",
						ParentID: "c1",
						TraceID:  "t1",
						FlowKey:  "place",
						BC:       "orders",
						Kind:     choreo.KindEvent,
						Name:     "OrderPlaced",
						Outcome:  choreo.OutcomeSucceeded,
						Metadata: map[string]any{"eventVersion": tc.version},
					},
				},
				Edges: []choreo.Edge{
					{From: "c1", To: "e1", TraceID: "t1"},
				},
				Flows: []choreo.Flow{
					{TraceID: "t1", AnchorNodeID: "c1", FlowKey: "place", Actor: "Customer", BC: "orders", Kind: choreo.KindCommand, Name: "PlaceOrder", Outcome: choreo.OutcomeSucceeded, NodeCount: 2},
				},
			}
			rep, err := spec.Verify(ws, snap, spec.VerifyConfig{})
			if err != nil {
				t.Fatalf("Verify: %v", err)
			}
			if rep.OK != tc.wantOK {
				t.Fatalf("Verify OK=%t, want %t; mismatches=%+v", rep.OK, tc.wantOK, rep.Mismatches)
			}
			if !tc.wantOK && !hasVerifyMismatch(rep, "version-mismatch", "OrderPlaced", tc.wantDetail) {
				t.Fatalf("expected version-mismatch containing %q, got %+v", tc.wantDetail, rep.Mismatches)
			}
		})
	}
}
