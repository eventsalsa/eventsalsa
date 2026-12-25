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
		return []choreo.RawNode{
			{ID: "c1", TraceID: "t1", FlowKey: "place", Actor: "Customer", BC: "ordering", Kind: choreo.KindCommand, Name: "PlaceOrder", Outcome: choreo.OutcomeSucceeded},
			{ID: "e1", ParentID: "c1", TraceID: "t1", FlowKey: "place", BC: "ordering", Kind: choreo.KindEvent, Name: "OrderPlaced", Outcome: choreo.OutcomeSucceeded},
			{ID: "pr1", ParentID: "e1", TraceID: "t1", FlowKey: "place", BC: "ordering", Kind: choreo.KindProjection, Name: "OrderView", Outcome: choreo.OutcomeSucceeded},
			{ID: "out1", ParentID: "e1", TraceID: "t1", FlowKey: "place", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryOutboundACL, Name: "OrderPlaced Outbound ACL", Contract: "ordering.integration.order_placed.v1", Outcome: choreo.OutcomeSucceeded},
			{ID: "ie1", ParentID: "out1", TraceID: "t1", FlowKey: "place", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryIntegrationEvent, Name: "OrderPlaced v1", Contract: "ordering.integration.order_placed.v1", Outcome: choreo.OutcomeSucceeded},
			{ID: "p1", ParentID: "e1", TraceID: "t1", FlowKey: "place", BC: "ordering", Kind: choreo.KindPolicy, Name: "OrderPolicy", Outcome: choreo.OutcomeSucceeded},
			{ID: "c2", ParentID: "p1", TraceID: "t1", FlowKey: "place", BC: "ordering", Kind: choreo.KindCommand, Name: "FollowUp", Outcome: choreo.OutcomeSucceeded},
			{ID: "e2", ParentID: "c2", TraceID: "t1", FlowKey: "place", BC: "ordering", Kind: choreo.KindEvent, Name: "Followed", Outcome: choreo.OutcomeSucceeded},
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
		{ID: "e1", ParentID: "c1", TraceID: "t1", FlowKey: "webhook-roundtrip", BC: "payments", Kind: choreo.KindEvent, Name: "PaymentCaptured", Outcome: choreo.OutcomeSucceeded},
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
