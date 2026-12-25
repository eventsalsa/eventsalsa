package spec_test

import (
	"testing"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/choreo/spec"
)

func TestVerify_DownstreamRejectionsFailSucceededFlow(t *testing.T) {
	t.Parallel()

	src := `context ordering {
  contract ordering.integration.order_placed.v1 {
    name "OrderPlaced v1"
  }
  event OrderPlaced v1
  event Followed v1
  external Stripe

  command PlaceOrder { emits OrderPlaced }
  command FollowUp { emits Followed }
  actor Customer { dispatches PlaceOrder }
  projection OrderView {
    on OrderPlaced
  }

  on OrderPlaced {
    projects OrderView
    publishes ordering.integration.order_placed.v1 via "OrderPlaced Outbound ACL"
  }

  policy OrderPolicy {
    on OrderPlaced {
      dispatches FollowUp
      calls Stripe via "Stripe ACL"
    }
  }
}

scenario "place" {
  flow ordering.PlaceOrder by Customer -> succeeded {
    reaches ordering.OrderPlaced, ordering.Followed
    publishes ordering.integration.order_placed.v1
    calls Stripe
  }
}
`
	ws := loadWorkspaceFromSource(t, "downstream_rejections.choreo", src)

	baseNodes := func() []choreo.RawNode {
		v1 := map[string]any{"eventVersion": 1}
		return []choreo.RawNode{
			{ID: "c1", TraceID: "t1", FlowKey: "place", Actor: "Customer", BC: "ordering", Kind: choreo.KindCommand, Name: "PlaceOrder", Outcome: choreo.OutcomeSucceeded},
			{ID: "e1", ParentID: "c1", TraceID: "t1", FlowKey: "place", BC: "ordering", Kind: choreo.KindEvent, Name: "OrderPlaced", Outcome: choreo.OutcomeSucceeded, Metadata: v1},
			{ID: "pr1", ParentID: "e1", TraceID: "t1", FlowKey: "place", BC: "ordering", Kind: choreo.KindProjection, Name: "OrderView", Delivery: choreo.DeliveryInline, Outcome: choreo.OutcomeSucceeded},
			{ID: "out1", ParentID: "e1", TraceID: "t1", FlowKey: "place", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryOutboundACL, Name: "OrderPlaced Outbound ACL", Contract: "ordering.integration.order_placed.v1", Outcome: choreo.OutcomeSucceeded},
			{ID: "ie1", ParentID: "out1", TraceID: "t1", FlowKey: "place", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryIntegrationEvent, Name: "OrderPlaced v1", Contract: "ordering.integration.order_placed.v1", Outcome: choreo.OutcomeSucceeded},
			{ID: "p1", ParentID: "e1", TraceID: "t1", FlowKey: "place", BC: "ordering", Kind: choreo.KindPolicy, Name: "OrderPolicy", Outcome: choreo.OutcomeSucceeded},
			{ID: "c2", ParentID: "p1", TraceID: "t1", FlowKey: "place", BC: "ordering", Kind: choreo.KindCommand, Name: "FollowUp", Outcome: choreo.OutcomeSucceeded},
			{ID: "e2", ParentID: "c2", TraceID: "t1", FlowKey: "place", BC: "ordering", Kind: choreo.KindEvent, Name: "Followed", Outcome: choreo.OutcomeSucceeded, Metadata: v1},
			{ID: "oext", ParentID: "p1", TraceID: "t1", FlowKey: "place", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryOutboundACL, Name: "Stripe ACL", External: "Stripe", Outcome: choreo.OutcomeSucceeded},
			{ID: "ext", ParentID: "oext", TraceID: "t1", FlowKey: "place", Kind: choreo.KindExternal, Name: "Stripe", Outcome: choreo.OutcomeSucceeded},
		}
	}

	t.Run("all_succeeded_passes", func(t *testing.T) {
		t.Parallel()
		snap, err := choreo.Canonicalize(baseNodes())
		if err != nil {
			t.Fatalf("Canonicalize: %v", err)
		}
		rep, err := spec.Verify(ws, snap, spec.VerifyConfig{})
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		if !rep.OK {
			t.Fatalf("expected clean snapshot to pass, got %+v", rep.Mismatches)
		}
	})

	cases := []struct {
		name           string
		failID         string
		wantElem       string
		wantExpectMiss string
	}{
		{name: "rejected_policy", failID: "p1", wantElem: "OrderPolicy"},
		{name: "rejected_projection", failID: "pr1", wantElem: "OrderView"},
		{name: "rejected_followup_command", failID: "c2", wantElem: "FollowUp"},
		{name: "rejected_event_cannot_satisfy_reaches", failID: "e2", wantElem: "Followed", wantExpectMiss: "reaches ordering.Followed"},
		{name: "rejected_integration_event_cannot_satisfy_publishes", failID: "ie1", wantElem: "OrderPlaced v1", wantExpectMiss: "publishes ordering.integration.order_placed.v1"},
		{name: "rejected_external_cannot_satisfy_calls", failID: "ext", wantElem: "Stripe", wantExpectMiss: "calls Stripe"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			nodes := baseNodes()
			for i := range nodes {
				if nodes[i].ID == tc.failID {
					nodes[i].Outcome = choreo.OutcomeRejected
					nodes[i].Error = "boom"
				}
			}
			snap, err := choreo.Canonicalize(nodes)
			if err != nil {
				t.Fatalf("Canonicalize: %v", err)
			}
			rep, err := spec.Verify(ws, snap, spec.VerifyConfig{AllowUnexercised: true})
			if err != nil {
				t.Fatalf("Verify: %v", err)
			}
			if rep.OK {
				t.Fatalf("expected Verify to fail for %s", tc.name)
			}
			if !hasVerifyMismatch(rep, "scenario-mismatch", "ordering.PlaceOrder", tc.wantElem) {
				t.Fatalf("expected scenario-mismatch naming %q, got %+v", tc.wantElem, rep.Mismatches)
			}
			if !hasVerifyMismatch(rep, "unexpected-rejection", tc.wantElem, "boom") {
				t.Fatalf("expected unexpected-rejection naming %q, got %+v", tc.wantElem, rep.Mismatches)
			}
			if tc.wantExpectMiss != "" && !hasVerifyMismatch(rep, "scenario-mismatch", tc.wantExpectMiss, "") {
				t.Fatalf("expected expectation mismatch %q, got %+v", tc.wantExpectMiss, rep.Mismatches)
			}
		})
	}
}

func TestVerify_DownstreamRejectionWithoutScenarioFails(t *testing.T) {
	t.Parallel()

	src := `context ordering {
  event OrderPlaced v1
  command PlaceOrder { emits OrderPlaced }
  actor Customer { dispatches PlaceOrder }
  policy NotifyPolicy {
    on OrderPlaced {
    }
  }
}
`
	ws := loadWorkspaceFromSource(t, "no_scenario_rejection.choreo", src)
	snap, err := choreo.Canonicalize([]choreo.RawNode{
		{ID: "c1", TraceID: "t1", Actor: "Customer", BC: "ordering", Kind: choreo.KindCommand, Name: "PlaceOrder", Outcome: choreo.OutcomeSucceeded},
		{ID: "e1", ParentID: "c1", TraceID: "t1", BC: "ordering", Kind: choreo.KindEvent, Name: "OrderPlaced", Outcome: choreo.OutcomeSucceeded},
		{ID: "p1", ParentID: "e1", TraceID: "t1", BC: "ordering", Kind: choreo.KindPolicy, Name: "NotifyPolicy", Outcome: choreo.OutcomeRejected, Error: "notify failed"},
	})
	if err != nil {
		t.Fatalf("Canonicalize: %v", err)
	}
	rep, err := spec.Verify(ws, snap, spec.VerifyConfig{AllowUnexercised: true})
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if rep.OK || !hasVerifyMismatch(rep, "unexpected-rejection", "NotifyPolicy", "notify failed") {
		t.Fatalf("expected unexpected-rejection for NotifyPolicy, got %+v", rep.Mismatches)
	}
}

func TestVerify_ValidEntryAndPreDomainRejectionsStillPass(t *testing.T) {
	t.Parallel()

	src := `context payments {
  event PaymentCaptured v1
  command HandleWebhook { emits PaymentCaptured }
  external Stripe {
    dispatches HandleWebhook via "Stripe Webhook ACL"
  }
}

scenario "webhook-rejected" {
  flow payments.HandleWebhook from Stripe -> rejected
}
`
	ws := loadWorkspaceFromSource(t, "predomain_rejected.choreo", src)
	snap, err := choreo.Canonicalize([]choreo.RawNode{
		{ID: "ext", TraceID: "t1", FlowKey: "webhook-rejected", Kind: choreo.KindExternal, Name: "Stripe", Outcome: choreo.OutcomeSucceeded},
		{ID: "in", ParentID: "ext", TraceID: "t1", FlowKey: "webhook-rejected", BC: "payments", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryInboundACL, Name: "Stripe Webhook ACL", External: "Stripe", Outcome: choreo.OutcomeRejected, Error: "invalid signature"},
		{ID: "c1", ParentID: "in", TraceID: "t1", FlowKey: "webhook-rejected", BC: "payments", Kind: choreo.KindCommand, Name: "HandleWebhook", External: "Stripe", Outcome: choreo.OutcomeRejected, Error: "invalid signature"},
	})
	if err != nil {
		t.Fatalf("Canonicalize: %v", err)
	}
	rep, err := spec.Verify(ws, snap, spec.VerifyConfig{AllowUnexercised: true})
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if !rep.OK {
		t.Fatalf("expected valid pre-domain and entry rejection to pass, got %+v", rep.Mismatches)
	}
}

func TestVerify_PolicyRequiresValidCausalSource(t *testing.T) {
	t.Parallel()

	src := `context ordering {
  event EventA v1
  event EventB v1
  event DoneA v1
  event DoneB v1

  command StartA { emits EventA }
  command StartB { emits EventB }
  command CmdA { emits DoneA }
  command CmdB { emits DoneB }

  actor Operator { dispatches StartA, StartB }

  policy MultiRulePolicy {
    on EventA {
      dispatches CmdA
    }
    on EventB {
      dispatches CmdB
    }
  }
}
`
	ws := loadWorkspaceFromSource(t, "policy_causal_source.choreo", src)

	t.Run("orphan_policy_fails_with_allow_unexercised", func(t *testing.T) {
		t.Parallel()
		snap, err := choreo.Canonicalize([]choreo.RawNode{
			{ID: "p1", TraceID: "t1", BC: "ordering", Kind: choreo.KindPolicy, Name: "MultiRulePolicy", Outcome: choreo.OutcomeSucceeded},
		})
		if err != nil {
			t.Fatalf("Canonicalize: %v", err)
		}
		rep, err := spec.Verify(ws, snap, spec.VerifyConfig{AllowUnexercised: true})
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		if rep.OK || !hasVerifyMismatch(rep, "missing-causal-source", "MultiRulePolicy", "no valid declared triggering source") {
			t.Fatalf("expected missing-causal-source for orphan policy, got %+v", rep.Mismatches)
		}
	})

	t.Run("orphan_policy_cannot_bypass_per_rule_edge_checks", func(t *testing.T) {
		t.Parallel()
		snap, err := choreo.Canonicalize([]choreo.RawNode{
			{ID: "p1", TraceID: "t1", BC: "ordering", Kind: choreo.KindPolicy, Name: "MultiRulePolicy", Outcome: choreo.OutcomeSucceeded},
			{ID: "c2", ParentID: "p1", TraceID: "t1", BC: "ordering", Kind: choreo.KindCommand, Name: "CmdA", Outcome: choreo.OutcomeSucceeded},
		})
		if err != nil {
			t.Fatalf("Canonicalize: %v", err)
		}
		rep, err := spec.Verify(ws, snap, spec.VerifyConfig{AllowUnexercised: true})
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		if rep.OK {
			t.Fatalf("expected orphan policy dispatching CmdA to fail")
		}
		if !hasVerifyMismatch(rep, "missing-causal-source", "MultiRulePolicy", "") {
			t.Fatalf("expected missing-causal-source, got %+v", rep.Mismatches)
		}
		if !hasVerifyMismatch(rep, "undeclared-edge", "MultiRulePolicy -> ordering:command:CmdA", "without a valid triggering source") {
			t.Fatalf("expected undeclared-edge for orphan policy dispatch, got %+v", rep.Mismatches)
		}
	})

	t.Run("policy_with_undeclared_parent_fails_per_rule_check", func(t *testing.T) {
		t.Parallel()
		snap, err := choreo.Canonicalize([]choreo.RawNode{
			{ID: "u1", TraceID: "t1", BC: "ordering", Kind: choreo.KindEvent, Name: "UnknownEvent", Outcome: choreo.OutcomeSucceeded},
			{ID: "p1", ParentID: "u1", TraceID: "t1", BC: "ordering", Kind: choreo.KindPolicy, Name: "MultiRulePolicy", Outcome: choreo.OutcomeSucceeded},
			{ID: "c2", ParentID: "p1", TraceID: "t1", BC: "ordering", Kind: choreo.KindCommand, Name: "CmdA", Outcome: choreo.OutcomeSucceeded},
		})
		if err != nil {
			t.Fatalf("Canonicalize: %v", err)
		}
		rep, err := spec.Verify(ws, snap, spec.VerifyConfig{AllowUnexercised: true})
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		if rep.OK {
			t.Fatalf("expected policy under undeclared event to fail")
		}
		if !hasVerifyMismatch(rep, "missing-causal-source", "MultiRulePolicy", "") {
			t.Fatalf("expected missing-causal-source, got %+v", rep.Mismatches)
		}
		if !hasVerifyMismatch(rep, "undeclared-edge", "MultiRulePolicy -> ordering:command:CmdA", "without a valid triggering source") {
			t.Fatalf("expected undeclared-edge rejecting fallback, got %+v", rep.Mismatches)
		}
	})

	t.Run("policy_with_command_parent_is_not_valid_trigger", func(t *testing.T) {
		t.Parallel()
		snap, err := choreo.Canonicalize([]choreo.RawNode{
			{ID: "c1", TraceID: "t1", Actor: "Operator", BC: "ordering", Kind: choreo.KindCommand, Name: "StartA", Outcome: choreo.OutcomeSucceeded},
			{ID: "p1", ParentID: "c1", TraceID: "t1", BC: "ordering", Kind: choreo.KindPolicy, Name: "MultiRulePolicy", Outcome: choreo.OutcomeSucceeded},
			{ID: "c2", ParentID: "p1", TraceID: "t1", BC: "ordering", Kind: choreo.KindCommand, Name: "CmdA", Outcome: choreo.OutcomeSucceeded},
		})
		if err != nil {
			t.Fatalf("Canonicalize: %v", err)
		}
		rep, err := spec.Verify(ws, snap, spec.VerifyConfig{AllowUnexercised: true})
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		if rep.OK {
			t.Fatalf("expected policy under command parent to fail")
		}
		if !hasVerifyMismatch(rep, "missing-causal-source", "MultiRulePolicy", "") {
			t.Fatalf("expected missing-causal-source, got %+v", rep.Mismatches)
		}
		if !hasVerifyMismatch(rep, "undeclared-edge", "MultiRulePolicy -> ordering:command:CmdA", "without a valid triggering source") {
			t.Fatalf("expected undeclared-edge for policy under command parent, got %+v", rep.Mismatches)
		}
	})
}

func TestVerify_InboundWebhookRootDoesNotSatisfyCalls(t *testing.T) {
	t.Parallel()

	src := `context payments {
  event PaymentCaptured v1

  command HandleWebhook {
    emits PaymentCaptured
  }

  external Stripe {
    dispatches HandleWebhook via "Stripe Webhook ACL"
  }

  policy ReconcilePolicy {
    on PaymentCaptured {
      calls Stripe via "Stripe Confirm ACL"
    }
  }
}

scenario "webhook-roundtrip" {
  flow payments.HandleWebhook from Stripe -> succeeded {
    reaches payments.PaymentCaptured
    calls Stripe
  }
}
`
	ws := loadWorkspaceFromSource(t, "inbound_webhook_calls.choreo", src)

	base := []choreo.RawNode{
		{ID: "ext-in", TraceID: "t1", FlowKey: "webhook-roundtrip", Kind: choreo.KindExternal, Name: "Stripe", Outcome: choreo.OutcomeSucceeded},
		{ID: "in1", ParentID: "ext-in", TraceID: "t1", FlowKey: "webhook-roundtrip", BC: "payments", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryInboundACL, Name: "Stripe Webhook ACL", External: "Stripe", Outcome: choreo.OutcomeSucceeded},
		{ID: "c1", ParentID: "in1", TraceID: "t1", FlowKey: "webhook-roundtrip", BC: "payments", Kind: choreo.KindCommand, Name: "HandleWebhook", External: "Stripe", Outcome: choreo.OutcomeSucceeded},
		{ID: "e1", ParentID: "c1", TraceID: "t1", FlowKey: "webhook-roundtrip", BC: "payments", Kind: choreo.KindEvent, Name: "PaymentCaptured", Outcome: choreo.OutcomeSucceeded, Metadata: map[string]any{"eventVersion": 1}},
	}

	t.Run("inbound_root_only_fails_calls_expectation", func(t *testing.T) {
		t.Parallel()
		snap, err := choreo.Canonicalize(base)
		if err != nil {
			t.Fatalf("Canonicalize: %v", err)
		}
		rep, err := spec.Verify(ws, snap, spec.VerifyConfig{AllowUnexercised: true})
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		if rep.OK || !hasVerifyMismatch(rep, "scenario-mismatch", "calls Stripe", "") {
			t.Fatalf("expected scenario-mismatch for missing outbound calls Stripe, got %+v", rep.Mismatches)
		}
	})

	t.Run("outbound_call_via_acl_downstream_of_anchor_passes", func(t *testing.T) {
		t.Parallel()
		nodes := append(append([]choreo.RawNode{}, base...),
			choreo.RawNode{ID: "p1", ParentID: "e1", TraceID: "t1", FlowKey: "webhook-roundtrip", BC: "payments", Kind: choreo.KindPolicy, Name: "ReconcilePolicy", Outcome: choreo.OutcomeSucceeded},
			choreo.RawNode{ID: "out1", ParentID: "p1", TraceID: "t1", FlowKey: "webhook-roundtrip", BC: "payments", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryOutboundACL, Name: "Stripe Confirm ACL", External: "Stripe", Outcome: choreo.OutcomeSucceeded},
			choreo.RawNode{ID: "ext-out", ParentID: "out1", TraceID: "t1", FlowKey: "webhook-roundtrip", Kind: choreo.KindExternal, Name: "Stripe", Outcome: choreo.OutcomeSucceeded},
		)
		snap, err := choreo.Canonicalize(nodes)
		if err != nil {
			t.Fatalf("Canonicalize: %v", err)
		}
		rep, err := spec.Verify(ws, snap, spec.VerifyConfig{})
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		if !rep.OK {
			t.Fatalf("expected outbound Stripe call via ACL to pass, got %+v", rep.Mismatches)
		}
	})

	t.Run("direct_external_child_without_outbound_acl_fails_calls_expectation", func(t *testing.T) {
		t.Parallel()
		nodes := append(append([]choreo.RawNode{}, base...),
			choreo.RawNode{ID: "ext-out", ParentID: "c1", TraceID: "t1", FlowKey: "webhook-roundtrip", Kind: choreo.KindExternal, Name: "Stripe", Outcome: choreo.OutcomeSucceeded},
		)
		snap, err := choreo.Canonicalize(nodes)
		if err != nil {
			t.Fatalf("Canonicalize: %v", err)
		}
		rep, err := spec.Verify(ws, snap, spec.VerifyConfig{AllowUnexercised: true})
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		if rep.OK || !hasVerifyMismatch(rep, "scenario-mismatch", "calls Stripe", "") {
			t.Fatalf("expected scenario-mismatch when outbound call bypasses outbound ACL, got %+v", rep.Mismatches)
		}
	})
}

func TestVerify_SnapshotEdgeAndParentIDIntegrity(t *testing.T) {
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
`
	ws := loadWorkspaceFromSource(t, "snapshot_integrity.choreo", src)

	t.Run("dangling_edge_missing_from_does_not_grant_has_incoming", func(t *testing.T) {
		t.Parallel()
		snap := &choreo.Snapshot{
			Version: choreo.SnapshotVersion,
			Nodes: []choreo.Node{
				{ID: "c2", TraceID: "t1", BC: "orders", Kind: choreo.KindCommand, Name: "FollowUp", Outcome: choreo.OutcomeSucceeded},
			},
			Edges: []choreo.Edge{
				{From: "missing-policy", To: "c2", TraceID: "t1"},
			},
		}
		rep, err := spec.Verify(ws, snap, spec.VerifyConfig{AllowUnexercised: true})
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		if rep.OK {
			t.Fatalf("expected Verify to fail for dangling edge")
		}
		if !hasVerifyMismatch(rep, "dangling-edge", "missing-policy -> c2", "") {
			t.Fatalf("expected dangling-edge mismatch, got %+v", rep.Mismatches)
		}
		if !hasVerifyMismatch(rep, "undeclared-node", "FollowUp", "") {
			t.Fatalf("expected dangling edge not to grant hasIncoming to orphan FollowUp, got %+v", rep.Mismatches)
		}
	})

	t.Run("dangling_edge_missing_to_fails", func(t *testing.T) {
		t.Parallel()
		snap := &choreo.Snapshot{
			Version: choreo.SnapshotVersion,
			Nodes: []choreo.Node{
				{ID: "c1", TraceID: "t1", Actor: "Operator", BC: "orders", Kind: choreo.KindCommand, Name: "Start", Outcome: choreo.OutcomeSucceeded},
			},
			Edges: []choreo.Edge{
				{From: "c1", To: "missing-event", TraceID: "t1"},
			},
		}
		rep, err := spec.Verify(ws, snap, spec.VerifyConfig{AllowUnexercised: true})
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		if rep.OK || !hasVerifyMismatch(rep, "dangling-edge", "c1 -> missing-event", "") {
			t.Fatalf("expected dangling-edge mismatch for missing To, got %+v", rep.Mismatches)
		}
	})

	t.Run("cross_trace_edge_fails", func(t *testing.T) {
		t.Parallel()
		snap := &choreo.Snapshot{
			Version: choreo.SnapshotVersion,
			Nodes: []choreo.Node{
				{ID: "c1", TraceID: "t1", Actor: "Operator", BC: "orders", Kind: choreo.KindCommand, Name: "Start", Outcome: choreo.OutcomeSucceeded},
				{ID: "e1", ParentID: "c1", TraceID: "t2", BC: "orders", Kind: choreo.KindEvent, Name: "Started", Outcome: choreo.OutcomeSucceeded},
			},
			Edges: []choreo.Edge{
				{From: "c1", To: "e1", TraceID: "t1"},
			},
		}
		rep, err := spec.Verify(ws, snap, spec.VerifyConfig{AllowUnexercised: true})
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		if rep.OK || !hasVerifyMismatch(rep, "cross-trace-edge", "Start", `from.traceID="t1", to.traceID="t2"`) {
			t.Fatalf("expected cross-trace-edge mismatch, got %+v", rep.Mismatches)
		}
	})

	t.Run("mismatched_edge_trace_id_fails", func(t *testing.T) {
		t.Parallel()
		snap := &choreo.Snapshot{
			Version: choreo.SnapshotVersion,
			Nodes: []choreo.Node{
				{ID: "c1", TraceID: "t1", Actor: "Operator", BC: "orders", Kind: choreo.KindCommand, Name: "Start", Outcome: choreo.OutcomeSucceeded},
				{ID: "e1", ParentID: "c1", TraceID: "t1", BC: "orders", Kind: choreo.KindEvent, Name: "Started", Outcome: choreo.OutcomeSucceeded},
			},
			Edges: []choreo.Edge{
				{From: "c1", To: "e1", TraceID: "t-other"},
			},
		}
		rep, err := spec.Verify(ws, snap, spec.VerifyConfig{AllowUnexercised: true})
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		if rep.OK || !hasVerifyMismatch(rep, "cross-trace-edge", "Start", `edge.traceID="t-other"`) {
			t.Fatalf("expected cross-trace-edge mismatch for Edge.TraceID, got %+v", rep.Mismatches)
		}
	})

	t.Run("non_empty_parent_id_without_matching_edge_fails", func(t *testing.T) {
		t.Parallel()
		snap := &choreo.Snapshot{
			Version: choreo.SnapshotVersion,
			Nodes: []choreo.Node{
				{ID: "c1", TraceID: "t1", Actor: "Operator", BC: "orders", Kind: choreo.KindCommand, Name: "Start", Outcome: choreo.OutcomeSucceeded},
				{ID: "e1", ParentID: "c1", TraceID: "t1", BC: "orders", Kind: choreo.KindEvent, Name: "Started", Outcome: choreo.OutcomeSucceeded},
			},
		}
		rep, err := spec.Verify(ws, snap, spec.VerifyConfig{AllowUnexercised: true})
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		if rep.OK || !hasVerifyMismatch(rep, "parent-edge-mismatch", "Started", "no matching edge") {
			t.Fatalf("expected parent-edge-mismatch for missing edge, got %+v", rep.Mismatches)
		}
	})

	t.Run("non_empty_parent_id_referencing_missing_node_fails", func(t *testing.T) {
		t.Parallel()
		snap := &choreo.Snapshot{
			Version: choreo.SnapshotVersion,
			Nodes: []choreo.Node{
				{ID: "e1", ParentID: "missing-cmd", TraceID: "t1", BC: "orders", Kind: choreo.KindEvent, Name: "Started", Outcome: choreo.OutcomeSucceeded},
			},
		}
		rep, err := spec.Verify(ws, snap, spec.VerifyConfig{AllowUnexercised: true})
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		if rep.OK || !hasVerifyMismatch(rep, "parent-edge-mismatch", "Started", "does not exist") {
			t.Fatalf("expected parent-edge-mismatch for missing parent node, got %+v", rep.Mismatches)
		}
	})

	t.Run("conflicting_parent_id_and_incoming_edge_fails", func(t *testing.T) {
		t.Parallel()
		snap := &choreo.Snapshot{
			Version: choreo.SnapshotVersion,
			Nodes: []choreo.Node{
				{ID: "c1", TraceID: "t1", Actor: "Operator", BC: "orders", Kind: choreo.KindCommand, Name: "Start", Outcome: choreo.OutcomeSucceeded},
				{ID: "e1", ParentID: "c1", TraceID: "t1", BC: "orders", Kind: choreo.KindEvent, Name: "Started", Outcome: choreo.OutcomeSucceeded},
				{ID: "p1", ParentID: "e1", TraceID: "t1", BC: "orders", Kind: choreo.KindPolicy, Name: "FollowUpPolicy", Outcome: choreo.OutcomeSucceeded},
				{ID: "c2", ParentID: "c1", TraceID: "t1", BC: "orders", Kind: choreo.KindCommand, Name: "FollowUp", Outcome: choreo.OutcomeSucceeded},
			},
			Edges: []choreo.Edge{
				{From: "c1", To: "e1", TraceID: "t1"},
				{From: "e1", To: "p1", TraceID: "t1"},
				{From: "p1", To: "c2", TraceID: "t1"},
			},
		}
		rep, err := spec.Verify(ws, snap, spec.VerifyConfig{AllowUnexercised: true})
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		if rep.OK || !hasVerifyMismatch(rep, "parent-edge-mismatch", "FollowUp", `incoming edge from "p1" disagrees with node parentID "c1"`) {
			t.Fatalf("expected parent-edge-mismatch for conflicting parentID and edge, got %+v", rep.Mismatches)
		}
	})
}

func TestVerify_AnchorInitiatorCrossCheck(t *testing.T) {
	t.Parallel()

	t.Run("secondary_entry_command_actor_does_not_satisfy_anchor_actor", func(t *testing.T) {
		t.Parallel()
		src := `context payments {
  event PaymentCaptured v1
  event OtherEvent v1

  command HandleWebhook { emits PaymentCaptured }
  command OtherCmd { emits OtherEvent }

  external Stripe {
    dispatches HandleWebhook via "Stripe Webhook ACL"
  }
  actor Customer {
    dispatches HandleWebhook, OtherCmd
  }
}

scenario "webhook-by-customer" {
  flow payments.HandleWebhook by Customer -> succeeded {
    reaches payments.PaymentCaptured
  }
}
`
		ws := loadWorkspaceFromSource(t, "secondary_entry_actor.choreo", src)
		snap := &choreo.Snapshot{
			Version: choreo.SnapshotVersion,
			Nodes: []choreo.Node{
				{ID: "ext", TraceID: "t1", FlowKey: "webhook-by-customer", Kind: choreo.KindExternal, Name: "Stripe", Outcome: choreo.OutcomeSucceeded},
				{ID: "in", ParentID: "ext", TraceID: "t1", FlowKey: "webhook-by-customer", BC: "payments", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryInboundACL, Name: "Stripe Webhook ACL", External: "Stripe", Outcome: choreo.OutcomeSucceeded},
				{ID: "c1", ParentID: "in", TraceID: "t1", FlowKey: "webhook-by-customer", BC: "payments", Kind: choreo.KindCommand, Name: "HandleWebhook", External: "Stripe", Outcome: choreo.OutcomeSucceeded},
				{ID: "e1", ParentID: "c1", TraceID: "t1", FlowKey: "webhook-by-customer", BC: "payments", Kind: choreo.KindEvent, Name: "PaymentCaptured", Outcome: choreo.OutcomeSucceeded},
				{ID: "c2", TraceID: "t1", FlowKey: "webhook-by-customer", Actor: "Customer", BC: "payments", Kind: choreo.KindCommand, Name: "OtherCmd", Outcome: choreo.OutcomeSucceeded},
				{ID: "e2", ParentID: "c2", TraceID: "t1", FlowKey: "webhook-by-customer", BC: "payments", Kind: choreo.KindEvent, Name: "OtherEvent", Outcome: choreo.OutcomeSucceeded},
			},
			Edges: []choreo.Edge{
				{From: "ext", To: "in", TraceID: "t1"},
				{From: "in", To: "c1", TraceID: "t1"},
				{From: "c1", To: "e1", TraceID: "t1"},
				{From: "c2", To: "e2", TraceID: "t1"},
			},
			Flows: []choreo.Flow{
				{TraceID: "t1", AnchorNodeID: "c1", FlowKey: "webhook-by-customer", External: "Stripe", BC: "payments", Kind: choreo.KindCommand, Name: "HandleWebhook", Outcome: choreo.OutcomeSucceeded},
			},
		}
		rep, err := spec.Verify(ws, snap, spec.VerifyConfig{AllowUnexercised: true})
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		if rep.OK || !hasVerifyMismatch(rep, "scenario-mismatch", "payments.HandleWebhook by Customer", "") {
			t.Fatalf("expected scenario-mismatch when only secondary entry command carries Customer, got %+v", rep.Mismatches)
		}
	})

	t.Run("missing_anchor_node_rejects_flow_actor_summary", func(t *testing.T) {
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
		ws := loadWorkspaceFromSource(t, "missing_anchor_actor.choreo", src)
		snap := &choreo.Snapshot{
			Version: choreo.SnapshotVersion,
			Nodes: []choreo.Node{
				{ID: "e1", TraceID: "t1", FlowKey: "place", BC: "orders", Kind: choreo.KindEvent, Name: "OrderPlaced", Outcome: choreo.OutcomeSucceeded},
			},
			Flows: []choreo.Flow{
				{TraceID: "t1", AnchorNodeID: "missing-anchor", FlowKey: "place", Actor: "Customer", BC: "orders", Kind: choreo.KindCommand, Name: "PlaceOrder", Outcome: choreo.OutcomeSucceeded},
			},
		}
		rep, err := spec.Verify(ws, snap, spec.VerifyConfig{AllowUnexercised: true})
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		if rep.OK || !hasVerifyMismatch(rep, "scenario-mismatch", "orders.PlaceOrder by Customer", "") {
			t.Fatalf("expected scenario-mismatch when anchor node is missing, got %+v", rep.Mismatches)
		}
	})

	t.Run("disagreeing_flow_actor_summary_rejected", func(t *testing.T) {
		t.Parallel()
		src := `context orders {
  event OrderPlaced v1
  command PlaceOrder { emits OrderPlaced }
  actor Customer { dispatches PlaceOrder }
  actor Admin { dispatches PlaceOrder }
}

scenario "place" {
  flow orders.PlaceOrder by Customer -> succeeded {
    reaches orders.OrderPlaced
  }
}
`
		ws := loadWorkspaceFromSource(t, "disagreeing_anchor_actor.choreo", src)
		snap := &choreo.Snapshot{
			Version: choreo.SnapshotVersion,
			Nodes: []choreo.Node{
				{ID: "c1", TraceID: "t1", FlowKey: "place", Actor: "Admin", BC: "orders", Kind: choreo.KindCommand, Name: "PlaceOrder", Outcome: choreo.OutcomeSucceeded},
				{ID: "e1", ParentID: "c1", TraceID: "t1", FlowKey: "place", BC: "orders", Kind: choreo.KindEvent, Name: "OrderPlaced", Outcome: choreo.OutcomeSucceeded},
			},
			Edges: []choreo.Edge{{From: "c1", To: "e1", TraceID: "t1"}},
			Flows: []choreo.Flow{
				{TraceID: "t1", AnchorNodeID: "c1", FlowKey: "place", Actor: "Customer", BC: "orders", Kind: choreo.KindCommand, Name: "PlaceOrder", Outcome: choreo.OutcomeSucceeded},
			},
		}
		rep, err := spec.Verify(ws, snap, spec.VerifyConfig{AllowUnexercised: true})
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		if rep.OK || !hasVerifyMismatch(rep, "scenario-mismatch", "orders.PlaceOrder by Customer", "") {
			t.Fatalf("expected scenario-mismatch when anchor actor disagrees with flow summary, got %+v", rep.Mismatches)
		}
	})

	t.Run("missing_anchor_node_rejects_flow_external_summary", func(t *testing.T) {
		t.Parallel()
		src := `context payments {
  event PaymentCaptured v1
  command HandleWebhook { emits PaymentCaptured }
  external Stripe { dispatches HandleWebhook via "Stripe ACL" }
}

scenario "webhook" {
  flow payments.HandleWebhook from Stripe -> succeeded {
    reaches payments.PaymentCaptured
  }
}
`
		ws := loadWorkspaceFromSource(t, "missing_anchor_external.choreo", src)
		snap := &choreo.Snapshot{
			Version: choreo.SnapshotVersion,
			Nodes: []choreo.Node{
				{ID: "e1", TraceID: "t1", FlowKey: "webhook", BC: "payments", Kind: choreo.KindEvent, Name: "PaymentCaptured", Outcome: choreo.OutcomeSucceeded},
			},
			Flows: []choreo.Flow{
				{TraceID: "t1", AnchorNodeID: "missing-anchor", FlowKey: "webhook", External: "Stripe", BC: "payments", Kind: choreo.KindCommand, Name: "HandleWebhook", Outcome: choreo.OutcomeSucceeded},
			},
		}
		rep, err := spec.Verify(ws, snap, spec.VerifyConfig{AllowUnexercised: true})
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		if rep.OK || !hasVerifyMismatch(rep, "scenario-mismatch", "payments.HandleWebhook from Stripe", "") {
			t.Fatalf("expected scenario-mismatch when external anchor node is missing, got %+v", rep.Mismatches)
		}
	})

	t.Run("disagreeing_flow_external_summary_rejected", func(t *testing.T) {
		t.Parallel()
		src := `context payments {
  event PaymentCaptured v1
  command HandleWebhook { emits PaymentCaptured }
  external Stripe { dispatches HandleWebhook via "Stripe ACL" }
  external PayPal { dispatches HandleWebhook via "PayPal ACL" }
}

scenario "webhook" {
  flow payments.HandleWebhook from Stripe -> succeeded {
    reaches payments.PaymentCaptured
  }
}
`
		ws := loadWorkspaceFromSource(t, "disagreeing_anchor_external.choreo", src)
		snap := &choreo.Snapshot{
			Version: choreo.SnapshotVersion,
			Nodes: []choreo.Node{
				{ID: "ext", TraceID: "t1", FlowKey: "webhook", Kind: choreo.KindExternal, Name: "PayPal", Outcome: choreo.OutcomeSucceeded},
				{ID: "in", ParentID: "ext", TraceID: "t1", FlowKey: "webhook", BC: "payments", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryInboundACL, Name: "PayPal ACL", External: "PayPal", Outcome: choreo.OutcomeSucceeded},
				{ID: "c1", ParentID: "in", TraceID: "t1", FlowKey: "webhook", BC: "payments", Kind: choreo.KindCommand, Name: "HandleWebhook", External: "PayPal", Outcome: choreo.OutcomeSucceeded},
				{ID: "e1", ParentID: "c1", TraceID: "t1", FlowKey: "webhook", BC: "payments", Kind: choreo.KindEvent, Name: "PaymentCaptured", Outcome: choreo.OutcomeSucceeded},
			},
			Edges: []choreo.Edge{
				{From: "ext", To: "in", TraceID: "t1"},
				{From: "in", To: "c1", TraceID: "t1"},
				{From: "c1", To: "e1", TraceID: "t1"},
			},
			Flows: []choreo.Flow{
				{TraceID: "t1", AnchorNodeID: "c1", FlowKey: "webhook", External: "Stripe", BC: "payments", Kind: choreo.KindCommand, Name: "HandleWebhook", Outcome: choreo.OutcomeSucceeded},
			},
		}
		rep, err := spec.Verify(ws, snap, spec.VerifyConfig{AllowUnexercised: true})
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		if rep.OK || !hasVerifyMismatch(rep, "scenario-mismatch", "payments.HandleWebhook from Stripe", "") {
			t.Fatalf("expected scenario-mismatch when anchor external disagrees with flow summary, got %+v", rep.Mismatches)
		}
	})
}

func TestVerify_ScenarioSingleTraceOppositeOutcomeAndNoopStrictness(t *testing.T) {
	t.Parallel()

	t.Run("partial_traces_cannot_union_expectations", func(t *testing.T) {
		t.Parallel()
		src := `context ordering {
  contract ordering.integration.order_placed.v1 {
    name "OrderPlaced v1"
  }
  event OrderPlaced v1
  external Stripe

  command PlaceOrder { emits OrderPlaced }
  actor Customer { dispatches PlaceOrder }

  on OrderPlaced {
    publishes ordering.integration.order_placed.v1 via "OrderPlaced Outbound ACL"
  }

  policy NotifyPolicy {
    on OrderPlaced {
      calls Stripe via "Stripe ACL"
    }
  }
}

scenario "place" {
  flow ordering.PlaceOrder by Customer -> succeeded {
    reaches ordering.OrderPlaced
    publishes ordering.integration.order_placed.v1
    calls Stripe
  }
}
`
		ws := loadWorkspaceFromSource(t, "no_union.choreo", src)
		snap, err := choreo.Canonicalize([]choreo.RawNode{
			// Trace 1 emits OrderPlaced and calls Stripe, but never publishes.
			{ID: "c1", TraceID: "t1", FlowKey: "place", Actor: "Customer", BC: "ordering", Kind: choreo.KindCommand, Name: "PlaceOrder", Outcome: choreo.OutcomeSucceeded},
			{ID: "e1", ParentID: "c1", TraceID: "t1", FlowKey: "place", BC: "ordering", Kind: choreo.KindEvent, Name: "OrderPlaced", Outcome: choreo.OutcomeSucceeded},
			{ID: "p1", ParentID: "e1", TraceID: "t1", FlowKey: "place", BC: "ordering", Kind: choreo.KindPolicy, Name: "NotifyPolicy", Outcome: choreo.OutcomeSucceeded},
			{ID: "oa1", ParentID: "p1", TraceID: "t1", FlowKey: "place", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryOutboundACL, Name: "Stripe ACL", External: "Stripe", Outcome: choreo.OutcomeSucceeded},
			{ID: "ext1", ParentID: "oa1", TraceID: "t1", FlowKey: "place", Kind: choreo.KindExternal, Name: "Stripe", Outcome: choreo.OutcomeSucceeded},
			// Trace 2 publishes the contract, but never calls Stripe.
			{ID: "c2", TraceID: "t2", FlowKey: "place", Actor: "Customer", BC: "ordering", Kind: choreo.KindCommand, Name: "PlaceOrder", Outcome: choreo.OutcomeSucceeded},
			{ID: "e2", ParentID: "c2", TraceID: "t2", FlowKey: "place", BC: "ordering", Kind: choreo.KindEvent, Name: "OrderPlaced", Outcome: choreo.OutcomeSucceeded},
			{ID: "out2", ParentID: "e2", TraceID: "t2", FlowKey: "place", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryOutboundACL, Name: "OrderPlaced Outbound ACL", Contract: "ordering.integration.order_placed.v1", Outcome: choreo.OutcomeSucceeded},
			{ID: "ie2", ParentID: "out2", TraceID: "t2", FlowKey: "place", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryIntegrationEvent, Name: "OrderPlaced v1", Contract: "ordering.integration.order_placed.v1", Outcome: choreo.OutcomeSucceeded},
		})
		if err != nil {
			t.Fatalf("Canonicalize: %v", err)
		}
		rep, err := spec.Verify(ws, snap, spec.VerifyConfig{AllowUnexercised: true})
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		if rep.OK || !hasVerifyMismatch(rep, "scenario-mismatch", "ordering.PlaceOrder", "no single scenario trace satisfied all") {
			t.Fatalf("expected single-trace scenario-mismatch, got %+v", rep.Mismatches)
		}
	})

	t.Run("undeclared_opposite_outcome_fails", func(t *testing.T) {
		t.Parallel()
		src := `context ordering {
  event OrderPlaced v1
  command PlaceOrder { emits OrderPlaced }
  actor Customer { dispatches PlaceOrder }
}

scenario "place" {
  flow ordering.PlaceOrder by Customer -> succeeded {
    reaches ordering.OrderPlaced
  }
}
`
		ws := loadWorkspaceFromSource(t, "opposite_outcome.choreo", src)
		snap, err := choreo.Canonicalize([]choreo.RawNode{
			{ID: "c1", TraceID: "t1", FlowKey: "place", Actor: "Customer", BC: "ordering", Kind: choreo.KindCommand, Name: "PlaceOrder", Outcome: choreo.OutcomeSucceeded},
			{ID: "e1", ParentID: "c1", TraceID: "t1", FlowKey: "place", BC: "ordering", Kind: choreo.KindEvent, Name: "OrderPlaced", Outcome: choreo.OutcomeSucceeded},
			{ID: "c2", TraceID: "t2", FlowKey: "place", Actor: "Customer", BC: "ordering", Kind: choreo.KindCommand, Name: "PlaceOrder", Outcome: choreo.OutcomeRejected, Error: "denied"},
		})
		if err != nil {
			t.Fatalf("Canonicalize: %v", err)
		}
		rep, err := spec.Verify(ws, snap, spec.VerifyConfig{AllowUnexercised: true})
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		if rep.OK || !hasVerifyMismatch(rep, "scenario-mismatch", "ordering.PlaceOrder", `outcome "rejected" not declared`) {
			t.Fatalf("expected unexpected outcome scenario-mismatch, got %+v", rep.Mismatches)
		}
	})

	t.Run("declared_opposite_outcome_sibling_passes", func(t *testing.T) {
		t.Parallel()
		src := `context ordering {
  event OrderPlaced v1
  command PlaceOrder { emits OrderPlaced }
  actor Customer { dispatches PlaceOrder }
}

scenario "place" {
  flow ordering.PlaceOrder by Customer -> succeeded {
    reaches ordering.OrderPlaced
  }
  flow ordering.PlaceOrder by Customer -> rejected
}
`
		ws := loadWorkspaceFromSource(t, "declared_opposite_outcome.choreo", src)
		snap, err := choreo.Canonicalize([]choreo.RawNode{
			{ID: "c1", TraceID: "t1", FlowKey: "place", Actor: "Customer", BC: "ordering", Kind: choreo.KindCommand, Name: "PlaceOrder", Outcome: choreo.OutcomeSucceeded},
			{ID: "e1", ParentID: "c1", TraceID: "t1", FlowKey: "place", BC: "ordering", Kind: choreo.KindEvent, Name: "OrderPlaced", Outcome: choreo.OutcomeSucceeded, Metadata: map[string]any{"eventVersion": 1}},
			{ID: "c2", TraceID: "t2", FlowKey: "place", Actor: "Customer", BC: "ordering", Kind: choreo.KindCommand, Name: "PlaceOrder", Outcome: choreo.OutcomeRejected, Error: "denied"},
		})
		if err != nil {
			t.Fatalf("Canonicalize: %v", err)
		}
		rep, err := spec.Verify(ws, snap, spec.VerifyConfig{AllowUnexercised: true})
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		if !rep.OK {
			t.Fatalf("expected declared opposite outcome sibling to pass, got %+v", rep.Mismatches)
		}
	})

	t.Run("bare_noop_does_not_excuse_uncovered_initiator_violation", func(t *testing.T) {
		t.Parallel()
		src := `context loans {
  event LoanCanceled v1
  command CancelLoan { emits LoanCanceled }
  actor Admin { dispatches CancelLoan }
  actor Customer { dispatches CancelLoan }
}

scenario "mixed" {
  flow loans.CancelLoan by Admin -> succeeded {
    reaches loans.LoanCanceled
  }
  flow loans.CancelLoan -> noop
}
`
		ws := loadWorkspaceFromSource(t, "bare_noop_mask.choreo", src)
		snap, err := choreo.Canonicalize([]choreo.RawNode{
			{ID: "s1", TraceID: "t1", FlowKey: "mixed", Actor: "Admin", BC: "loans", Kind: choreo.KindCommand, Name: "CancelLoan", Outcome: choreo.OutcomeSucceeded},
			{ID: "e1", ParentID: "s1", TraceID: "t1", FlowKey: "mixed", BC: "loans", Kind: choreo.KindEvent, Name: "LoanCanceled", Outcome: choreo.OutcomeSucceeded},
			{ID: "n1", TraceID: "t2", FlowKey: "mixed", Actor: "Customer", BC: "loans", Kind: choreo.KindCommand, Name: "CancelLoan", Outcome: choreo.OutcomeSucceeded},
			{ID: "n2", TraceID: "t3", FlowKey: "mixed", Actor: "Customer", BC: "loans", Kind: choreo.KindCommand, Name: "CancelLoan", Outcome: choreo.OutcomeSucceeded},
			{ID: "e3", ParentID: "n2", TraceID: "t3", FlowKey: "mixed", BC: "loans", Kind: choreo.KindEvent, Name: "LoanCanceled", Outcome: choreo.OutcomeSucceeded},
		})
		if err != nil {
			t.Fatalf("Canonicalize: %v", err)
		}
		rep, err := spec.Verify(ws, snap, spec.VerifyConfig{AllowUnexercised: true})
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		if rep.OK || !hasVerifyMismatch(rep, "scenario-mismatch", "noop loans.CancelLoan", `noop flow emitted event "LoanCanceled"`) {
			t.Fatalf("expected bare noop to reject uncovered Customer violation, got %+v", rep.Mismatches)
		}
	})

	t.Run("noop_and_rejected_forbid_unrelated_external_root", func(t *testing.T) {
		t.Parallel()
		src := `context loans {
  event LoanCanceled v1
  command CancelLoan { emits LoanCanceled }
  actor Customer { dispatches CancelLoan }
  external Stripe
}

scenario "cancel-noop" {
  flow loans.CancelLoan by Customer -> noop
}

scenario "cancel-rejected" {
  flow loans.CancelLoan by Customer -> rejected
}
`
		ws := loadWorkspaceFromSource(t, "external_in_noop_rejected.choreo", src)

		noopSnap := &choreo.Snapshot{
			Version: choreo.SnapshotVersion,
			Nodes: []choreo.Node{
				{ID: "c1", TraceID: "t1", FlowKey: "cancel-noop", Actor: "Customer", BC: "loans", Kind: choreo.KindCommand, Name: "CancelLoan", Outcome: choreo.OutcomeSucceeded},
				{ID: "ext", TraceID: "t1", FlowKey: "cancel-noop", Kind: choreo.KindExternal, Name: "Stripe", Outcome: choreo.OutcomeSucceeded},
			},
			Flows: []choreo.Flow{
				{TraceID: "t1", AnchorNodeID: "c1", FlowKey: "cancel-noop", Actor: "Customer", BC: "loans", Kind: choreo.KindCommand, Name: "CancelLoan", Outcome: choreo.OutcomeSucceeded},
			},
		}
		noopRep, err := spec.Verify(ws, noopSnap, spec.VerifyConfig{AllowUnexercised: true})
		if err != nil {
			t.Fatalf("Verify noop: %v", err)
		}
		if noopRep.OK || !hasVerifyMismatch(noopRep, "scenario-mismatch", "noop loans.CancelLoan", `noop flow emitted external "Stripe"`) {
			t.Fatalf("expected noop flow to reject unrelated external root, got %+v", noopRep.Mismatches)
		}

		rejSnap := &choreo.Snapshot{
			Version: choreo.SnapshotVersion,
			Nodes: []choreo.Node{
				{ID: "c1", TraceID: "t2", FlowKey: "cancel-rejected", Actor: "Customer", BC: "loans", Kind: choreo.KindCommand, Name: "CancelLoan", Outcome: choreo.OutcomeRejected},
				{ID: "ext", TraceID: "t2", FlowKey: "cancel-rejected", Kind: choreo.KindExternal, Name: "Stripe", Outcome: choreo.OutcomeSucceeded},
			},
			Flows: []choreo.Flow{
				{TraceID: "t2", AnchorNodeID: "c1", FlowKey: "cancel-rejected", Actor: "Customer", BC: "loans", Kind: choreo.KindCommand, Name: "CancelLoan", Outcome: choreo.OutcomeRejected},
			},
		}
		rejRep, err := spec.Verify(ws, rejSnap, spec.VerifyConfig{AllowUnexercised: true})
		if err != nil {
			t.Fatalf("Verify rejected: %v", err)
		}
		if rejRep.OK || !hasVerifyMismatch(rejRep, "scenario-mismatch", "rejected loans.CancelLoan", `rejected flow emitted external "Stripe"`) {
			t.Fatalf("expected rejected flow to reject unrelated external root, got %+v", rejRep.Mismatches)
		}
	})
}

func TestVerify_StrictDeliveryEventVersionAndToInt(t *testing.T) {
	t.Parallel()

	src := `context orders {
  event OrderPlaced v1
  event OrderPlaced v2
  command PlaceOrder { emits OrderPlaced }
  actor Customer { dispatches PlaceOrder }
  projection OrderView {
    on OrderPlaced
    delivery async
  }
}

scenario "place" {
  flow orders.PlaceOrder by Customer -> succeeded {
    reaches orders.OrderPlaced
  }
}
`
	ws := loadWorkspaceFromSource(t, "strict_meta.choreo", src)

	t.Run("compiled_snapshot_stamps_latest_event_version", func(t *testing.T) {
		t.Parallel()
		compiled, err := spec.CompileSnapshot(ws)
		if err != nil {
			t.Fatalf("CompileSnapshot: %v", err)
		}
		var sawEvent bool
		for _, n := range compiled.Nodes {
			if n.Kind == choreo.KindEvent && n.Name == "OrderPlaced" {
				sawEvent = true
				if n.Metadata == nil || n.Metadata["eventVersion"] != 2 {
					t.Fatalf("expected compiled eventVersion=2, got %+v", n.Metadata)
				}
			}
		}
		if !sawEvent {
			t.Fatal("expected compiled snapshot to include OrderPlaced event")
		}
		rep, err := spec.Verify(ws, compiled, spec.VerifyConfig{})
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		if !rep.OK {
			t.Fatalf("expected compiled snapshot to verify cleanly, got %+v", rep.Mismatches)
		}
	})

	t.Run("omitted_event_version_and_delivery_fail", func(t *testing.T) {
		t.Parallel()
		snap, err := choreo.Canonicalize([]choreo.RawNode{
			{ID: "c1", TraceID: "t1", FlowKey: "place", Actor: "Customer", BC: "orders", Kind: choreo.KindCommand, Name: "PlaceOrder", Outcome: choreo.OutcomeSucceeded},
			{ID: "e1", ParentID: "c1", TraceID: "t1", FlowKey: "place", BC: "orders", Kind: choreo.KindEvent, Name: "OrderPlaced", Outcome: choreo.OutcomeSucceeded},
			{ID: "p1", ParentID: "e1", TraceID: "t1", FlowKey: "place", BC: "orders", Kind: choreo.KindProjection, Name: "OrderView", Outcome: choreo.OutcomeSucceeded},
		})
		if err != nil {
			t.Fatalf("Canonicalize: %v", err)
		}
		rep, err := spec.Verify(ws, snap, spec.VerifyConfig{})
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		if rep.OK {
			t.Fatal("expected omitted eventVersion and delivery to fail")
		}
		if !hasVerifyMismatch(rep, "version-mismatch", "OrderPlaced", "omitted eventVersion") {
			t.Fatalf("expected version-mismatch for omitted eventVersion, got %+v", rep.Mismatches)
		}
		if !hasVerifyMismatch(rep, "delivery-mismatch", "OrderView", "omitted delivery") {
			t.Fatalf("expected delivery-mismatch for omitted delivery, got %+v", rep.Mismatches)
		}
	})

	t.Run("toInt_handles_standard_go_integer_kinds", func(t *testing.T) {
		t.Parallel()
		cases := []struct {
			name    string
			version any
			wantOK  bool
		}{
			{name: "int8_1", version: int8(1), wantOK: true},
			{name: "int16_1", version: int16(1), wantOK: true},
			{name: "int32_1", version: int32(1), wantOK: true},
			{name: "uint_1", version: uint(1), wantOK: true},
			{name: "uint8_1", version: uint8(1), wantOK: true},
			{name: "uint16_1", version: uint16(1), wantOK: true},
			{name: "uint32_1", version: uint32(1), wantOK: true},
			{name: "uint64_1", version: uint64(1), wantOK: true},
			{name: "uint64_overflow", version: ^uint64(0), wantOK: false},
			{name: "uint_max_overflow", version: ^uint(0), wantOK: false},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				snap := &choreo.Snapshot{
					Version: choreo.SnapshotVersion,
					Nodes: []choreo.Node{
						{ID: "c1", TraceID: "t1", FlowKey: "place", Actor: "Customer", BC: "orders", Kind: choreo.KindCommand, Name: "PlaceOrder", Outcome: choreo.OutcomeSucceeded},
						{ID: "e1", ParentID: "c1", TraceID: "t1", FlowKey: "place", BC: "orders", Kind: choreo.KindEvent, Name: "OrderPlaced", Outcome: choreo.OutcomeSucceeded, Metadata: map[string]any{"eventVersion": tc.version}},
						{ID: "p1", ParentID: "e1", TraceID: "t1", FlowKey: "place", BC: "orders", Kind: choreo.KindProjection, Name: "OrderView", Delivery: choreo.DeliveryAsync, Outcome: choreo.OutcomeSucceeded},
					},
					Edges: []choreo.Edge{
						{From: "c1", To: "e1", TraceID: "t1"},
						{From: "e1", To: "p1", TraceID: "t1"},
					},
					Flows: []choreo.Flow{
						{TraceID: "t1", AnchorNodeID: "c1", FlowKey: "place", Actor: "Customer", BC: "orders", Kind: choreo.KindCommand, Name: "PlaceOrder", Outcome: choreo.OutcomeSucceeded},
					},
				}
				rep, err := spec.Verify(ws, snap, spec.VerifyConfig{})
				if err != nil {
					t.Fatalf("Verify: %v", err)
				}
				if rep.OK != tc.wantOK {
					t.Fatalf("version=%T(%v) OK=%t, want %t; mismatches=%+v", tc.version, tc.version, rep.OK, tc.wantOK, rep.Mismatches)
				}
			})
		}
	})
}

func TestVerify_AmbiguousNormalizedTableFallbackRejected(t *testing.T) {
	t.Parallel()

	src := `context orders {
  event OrderPlaced v1
  command PlaceOrder { emits OrderPlaced }
  actor Customer { dispatches PlaceOrder }
  projection P1 {
    on OrderPlaced
    table "orders.shared"
  }
  projection P2 {
    on OrderPlaced
    table "orders.shared"
  }
}

scenario "place" {
  flow orders.PlaceOrder by Customer -> succeeded {
    reaches orders.OrderPlaced
  }
}
`
	ws := loadWorkspaceFromSource(t, "ambiguous_norm_table.choreo", src)

	snap, err := choreo.Canonicalize([]choreo.RawNode{
		{ID: "c1", TraceID: "t1", FlowKey: "place", Actor: "Customer", BC: "orders", Kind: choreo.KindCommand, Name: "PlaceOrder", Outcome: choreo.OutcomeSucceeded},
		{ID: "e1", ParentID: "c1", TraceID: "t1", FlowKey: "place", BC: "orders", Kind: choreo.KindEvent, Name: "OrderPlaced", Outcome: choreo.OutcomeSucceeded, Metadata: map[string]any{"eventVersion": 1}},
		{ID: "p1", ParentID: "e1", TraceID: "t1", FlowKey: "place", BC: "orders", Kind: choreo.KindProjection, Name: "orders_shared", Delivery: choreo.DeliveryInline, Outcome: choreo.OutcomeSucceeded},
	})
	if err != nil {
		t.Fatalf("Canonicalize: %v", err)
	}
	rep, err := spec.Verify(ws, snap, spec.VerifyConfig{})
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if rep.OK {
		t.Fatal("expected ambiguous normalized table fallback to fail")
	}
	if !hasVerifyMismatch(rep, "undeclared-node", "orders:projection:orders_shared", "") {
		t.Fatalf("expected undeclared-node for orders_shared, got %+v", rep.Mismatches)
	}
	if !hasVerifyMismatch(rep, "missing-node", "projection P1", "") || !hasVerifyMismatch(rep, "missing-node", "projection P2", "") {
		t.Fatalf("expected missing-node for both P1 and P2, got %+v", rep.Mismatches)
	}
}
