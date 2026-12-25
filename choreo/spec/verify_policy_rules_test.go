package spec_test

import (
	"slices"
	"strings"
	"testing"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/choreo/spec"
)

func TestVerify_DeduplicatesExpectedContracts(t *testing.T) {
	t.Parallel()

	src := `context ordering {
  contract ordering.integration.order_placed.v1 {
    name "OrderPlaced v1"
  }
  event OrderPlaced v1
  event OrderUpdated v1
  external Stripe {
    dispatches ReceiveWebhook via "Stripe Webhook ACL"
  }
  command PlaceOrder { emits OrderPlaced }
  command UpdateOrder { emits OrderUpdated }
  command ReceiveWebhook { emits OrderPlaced }
  command HandlePlaced { emits OrderUpdated }
  command HandleFallback { emits OrderUpdated }
  actor Operator { dispatches PlaceOrder, UpdateOrder }

  on OrderPlaced {
    publishes ordering.integration.order_placed.v1 via "OrderPlaced Outbound ACL"
  }
  on OrderUpdated {
    publishes ordering.integration.order_placed.v1 via "OrderPlaced Outbound ACL 2"
  }

  policy SharedPolicy {
    on OrderPlaced when "primary" {
      calls Stripe via "Stripe ACL"
    }
    on OrderPlaced when "secondary" {
      calls Stripe via "Stripe ACL"
    }
    on contract ordering.integration.order_placed.v1 via "OrderPlaced Inbound ACL" when "first" {
      dispatches HandlePlaced
    }
    on contract ordering.integration.order_placed.v1 via "OrderPlaced Inbound ACL" when "second" {
      dispatches HandleFallback
    }
  }
}

context billing {
  command SyncWebhook { emits Synced }
  event Synced v1
  external Stripe {
    dispatches SyncWebhook via "Billing Stripe ACL"
  }
}

scenario "s" {
  flow ordering.PlaceOrder by Operator -> succeeded {
    reaches ordering.OrderPlaced
    publishes ordering.integration.order_placed.v1
  }
}
`
	ws := loadWorkspaceFromSource(t, "dedup.choreo", src)
	empty := &choreo.Snapshot{Version: choreo.SnapshotVersion}

	wantCounts := map[string]int{
		"outbound-acl ordering.integration.order_placed.v1":      1,
		"integration-event ordering.integration.order_placed.v1": 1,
		"inbound-acl ordering.integration.order_placed.v1":       1,
		"outbound-external-acl Stripe":                           1,
		"inbound-external-acl Stripe":                            2, // one per context (ordering, billing)
	}

	var first []spec.Mismatch
	for i := range 20 {
		rep, err := spec.Verify(ws, empty, spec.VerifyConfig{})
		if err != nil {
			t.Fatalf("iter %d Verify: %v", i, err)
		}
		if rep.OK {
			t.Fatalf("iter %d expected mismatches for empty snapshot", i)
		}
		if i == 0 {
			first = rep.Mismatches
		} else if !slices.Equal(first, rep.Mismatches) {
			t.Fatalf("iter %d mismatches not deterministic:\nfirst: %+v\ngot:   %+v", i, first, rep.Mismatches)
		}
		gotCounts := make(map[string]int)
		for _, mm := range rep.Mismatches {
			if mm.Kind == "missing-contract" {
				gotCounts[mm.Element]++
			}
		}
		for elem, want := range wantCounts {
			if gotCounts[elem] != want {
				t.Fatalf("iter %d missing-contract %q count = %d, want %d (all: %+v)", i, elem, gotCounts[elem], want, rep.Mismatches)
			}
		}
	}
}

func TestVerify_PolicyRuleCausalEdges(t *testing.T) {
	t.Parallel()

	src := `context ordering {
  contract ordering.integration.order_placed.v1 {
    name "OrderPlaced v1"
  }
  event EventA v1
  event EventB v1
  event EventC v1
  event DoneA v1
  event DoneB v1
  event DoneC v1
  external ExtA
  external ExtB

  command StartA { emits EventA }
  command StartB { emits EventB }
  command CmdA { emits DoneA }
  command CmdB { emits DoneB }
  command CmdC { emits DoneC }

  actor Operator { dispatches StartA, StartB }

  on EventA {
    publishes ordering.integration.order_placed.v1 via "OrderPlaced Outbound ACL"
  }

  policy MultiRulePolicy {
    on EventA {
      dispatches CmdA
      calls ExtA via "ExtA ACL"
    }
    on EventB {
      dispatches CmdB
      calls ExtB via "ExtB ACL"
    }
    on contract ordering.integration.order_placed.v1 via "OrderPlaced Inbound ACL" {
      dispatches CmdC
    }
  }
}

scenario "flow-a" {
  flow ordering.StartA by Operator -> succeeded {
    reaches ordering.EventA, ordering.DoneA, ordering.DoneC
    publishes ordering.integration.order_placed.v1
    calls ExtA
  }
}

scenario "flow-b" {
  flow ordering.StartB by Operator -> succeeded {
    reaches ordering.EventB, ordering.DoneB
    calls ExtB
  }
}
`
	ws := loadWorkspaceFromSource(t, "policy_rules.choreo", src)

	hasMismatch := func(rep *spec.VerifyReport, kind, elemSub, detailSub string) bool {
		for _, mm := range rep.Mismatches {
			if mm.Kind == kind &&
				(elemSub == "" || strings.Contains(mm.Element, elemSub)) &&
				(detailSub == "" || strings.Contains(mm.Detail, detailSub)) {
				return true
			}
		}
		return false
	}

	t.Run("valid_same_rule_edges_pass", func(t *testing.T) {
		t.Parallel()
		compiled, err := spec.CompileSnapshot(ws)
		if err != nil {
			t.Fatalf("CompileSnapshot: %v", err)
		}
		rep, err := spec.Verify(ws, compiled, spec.VerifyConfig{})
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		if !rep.OK {
			t.Fatalf("expected clean verification, got %+v", rep.Mismatches)
		}
	})

	t.Run("cross_rule_event_to_other_command_fails", func(t *testing.T) {
		t.Parallel()
		snap, err := choreo.Canonicalize([]choreo.RawNode{
			{ID: "c1", TraceID: "t1", FlowKey: "flow-a", Actor: "Operator", BC: "ordering", Kind: choreo.KindCommand, Name: "StartA", Outcome: choreo.OutcomeSucceeded},
			{ID: "e1", ParentID: "c1", TraceID: "t1", FlowKey: "flow-a", BC: "ordering", Kind: choreo.KindEvent, Name: "EventA", Outcome: choreo.OutcomeSucceeded},
			{ID: "p1", ParentID: "e1", TraceID: "t1", FlowKey: "flow-a", BC: "ordering", Kind: choreo.KindPolicy, Name: "MultiRulePolicy", Outcome: choreo.OutcomeSucceeded},
			{ID: "c2", ParentID: "p1", TraceID: "t1", FlowKey: "flow-a", BC: "ordering", Kind: choreo.KindCommand, Name: "CmdB", Outcome: choreo.OutcomeSucceeded},
		})
		if err != nil {
			t.Fatalf("Canonicalize: %v", err)
		}
		rep, err := spec.Verify(ws, snap, spec.VerifyConfig{AllowUnexercised: true})
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		if rep.OK || !hasMismatch(rep, "undeclared-edge", "ordering:policy:MultiRulePolicy -> ordering:command:CmdB", "evt:ordering:EventA") {
			t.Fatalf("expected undeclared-edge for EventA -> MultiRulePolicy -> CmdB, got %+v", rep.Mismatches)
		}
	})

	t.Run("cross_rule_event_to_other_external_acl_fails", func(t *testing.T) {
		t.Parallel()
		snap, err := choreo.Canonicalize([]choreo.RawNode{
			{ID: "c1", TraceID: "t1", FlowKey: "flow-a", Actor: "Operator", BC: "ordering", Kind: choreo.KindCommand, Name: "StartA", Outcome: choreo.OutcomeSucceeded},
			{ID: "e1", ParentID: "c1", TraceID: "t1", FlowKey: "flow-a", BC: "ordering", Kind: choreo.KindEvent, Name: "EventA", Outcome: choreo.OutcomeSucceeded},
			{ID: "p1", ParentID: "e1", TraceID: "t1", FlowKey: "flow-a", BC: "ordering", Kind: choreo.KindPolicy, Name: "MultiRulePolicy", Outcome: choreo.OutcomeSucceeded},
			{ID: "acl", ParentID: "p1", TraceID: "t1", FlowKey: "flow-a", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryOutboundACL, Name: "ExtB ACL", External: "ExtB", Outcome: choreo.OutcomeSucceeded},
			{ID: "ext", ParentID: "acl", TraceID: "t1", FlowKey: "flow-a", BC: "", Kind: choreo.KindExternal, Name: "ExtB", Outcome: choreo.OutcomeSucceeded},
		})
		if err != nil {
			t.Fatalf("Canonicalize: %v", err)
		}
		rep, err := spec.Verify(ws, snap, spec.VerifyConfig{AllowUnexercised: true})
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		if rep.OK || !hasMismatch(rep, "undeclared-edge", "ordering:policy:MultiRulePolicy -> ordering:ExtB ACL(ext:ExtB)", "evt:ordering:EventA") {
			t.Fatalf("expected undeclared-edge for EventA -> MultiRulePolicy -> ExtB ACL, got %+v", rep.Mismatches)
		}
	})

	t.Run("cross_rule_contract_to_event_command_fails", func(t *testing.T) {
		t.Parallel()
		snap, err := choreo.Canonicalize([]choreo.RawNode{
			{ID: "c1", TraceID: "t1", FlowKey: "flow-a", Actor: "Operator", BC: "ordering", Kind: choreo.KindCommand, Name: "StartA", Outcome: choreo.OutcomeSucceeded},
			{ID: "e1", ParentID: "c1", TraceID: "t1", FlowKey: "flow-a", BC: "ordering", Kind: choreo.KindEvent, Name: "EventA", Outcome: choreo.OutcomeSucceeded},
			{ID: "out", ParentID: "e1", TraceID: "t1", FlowKey: "flow-a", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryOutboundACL, Name: "OrderPlaced Outbound ACL", Contract: "ordering.integration.order_placed.v1", Outcome: choreo.OutcomeSucceeded},
			{ID: "ie", ParentID: "out", TraceID: "t1", FlowKey: "flow-a", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryIntegrationEvent, Name: "OrderPlaced v1", Contract: "ordering.integration.order_placed.v1", Outcome: choreo.OutcomeSucceeded},
			{ID: "in", ParentID: "ie", TraceID: "t1", FlowKey: "flow-a", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryInboundACL, Name: "OrderPlaced Inbound ACL", Contract: "ordering.integration.order_placed.v1", Outcome: choreo.OutcomeSucceeded},
			{ID: "p1", ParentID: "in", TraceID: "t1", FlowKey: "flow-a", BC: "ordering", Kind: choreo.KindPolicy, Name: "MultiRulePolicy", Outcome: choreo.OutcomeSucceeded},
			{ID: "c2", ParentID: "p1", TraceID: "t1", FlowKey: "flow-a", BC: "ordering", Kind: choreo.KindCommand, Name: "CmdA", Outcome: choreo.OutcomeSucceeded},
		})
		if err != nil {
			t.Fatalf("Canonicalize: %v", err)
		}
		rep, err := spec.Verify(ws, snap, spec.VerifyConfig{AllowUnexercised: true})
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		if rep.OK || !hasMismatch(rep, "undeclared-edge", "ordering:policy:MultiRulePolicy -> ordering:command:CmdA", "bnd:ordering:inbound-acl:ordering.integration.order_placed.v1") {
			t.Fatalf("expected undeclared-edge for contract -> MultiRulePolicy -> CmdA, got %+v", rep.Mismatches)
		}
	})

	t.Run("cross_rule_event_to_contract_command_fails", func(t *testing.T) {
		t.Parallel()
		snap, err := choreo.Canonicalize([]choreo.RawNode{
			{ID: "c1", TraceID: "t1", FlowKey: "flow-a", Actor: "Operator", BC: "ordering", Kind: choreo.KindCommand, Name: "StartA", Outcome: choreo.OutcomeSucceeded},
			{ID: "e1", ParentID: "c1", TraceID: "t1", FlowKey: "flow-a", BC: "ordering", Kind: choreo.KindEvent, Name: "EventA", Outcome: choreo.OutcomeSucceeded},
			{ID: "p1", ParentID: "e1", TraceID: "t1", FlowKey: "flow-a", BC: "ordering", Kind: choreo.KindPolicy, Name: "MultiRulePolicy", Outcome: choreo.OutcomeSucceeded},
			{ID: "c2", ParentID: "p1", TraceID: "t1", FlowKey: "flow-a", BC: "ordering", Kind: choreo.KindCommand, Name: "CmdC", Outcome: choreo.OutcomeSucceeded},
		})
		if err != nil {
			t.Fatalf("Canonicalize: %v", err)
		}
		rep, err := spec.Verify(ws, snap, spec.VerifyConfig{AllowUnexercised: true})
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		if rep.OK || !hasMismatch(rep, "undeclared-edge", "ordering:policy:MultiRulePolicy -> ordering:command:CmdC", "evt:ordering:EventA") {
			t.Fatalf("expected undeclared-edge for EventA -> MultiRulePolicy -> CmdC, got %+v", rep.Mismatches)
		}
	})

	t.Run("parent_id_without_incoming_edge_still_enforces_rule", func(t *testing.T) {
		t.Parallel()
		snap := &choreo.Snapshot{
			Version: choreo.SnapshotVersion,
			Nodes: []choreo.Node{
				{ID: "c1", TraceID: "t1", FlowKey: "flow-a", Actor: "Operator", BC: "ordering", Kind: choreo.KindCommand, Name: "StartA"},
				{ID: "e1", ParentID: "c1", TraceID: "t1", FlowKey: "flow-a", BC: "ordering", Kind: choreo.KindEvent, Name: "EventA"},
				{ID: "p1", ParentID: "e1", TraceID: "t1", FlowKey: "flow-a", BC: "ordering", Kind: choreo.KindPolicy, Name: "MultiRulePolicy"},
				{ID: "c2", ParentID: "p1", TraceID: "t1", FlowKey: "flow-a", BC: "ordering", Kind: choreo.KindCommand, Name: "CmdB"},
			},
			Edges: []choreo.Edge{
				{From: "p1", To: "c2", TraceID: "t1"},
			},
		}
		rep, err := spec.Verify(ws, snap, spec.VerifyConfig{AllowUnexercised: true})
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		if rep.OK || !hasMismatch(rep, "undeclared-edge", "ordering:policy:MultiRulePolicy -> ordering:command:CmdB", "evt:ordering:EventA") {
			t.Fatalf("expected undeclared-edge when source is carried via ParentID only, got %+v", rep.Mismatches)
		}
	})
}

func TestVerify_PolicyRuleWhenGuardsAndTriggers(t *testing.T) {
	t.Parallel()

	src := `context orders {
  event EventTop v1
  event EventA v1
  event EventB v1
  event Done v1

  command StartTop { emits EventTop }
  command StartA { emits EventA }
  command StartB { emits EventB }
  command CmdTop { emits Done }
  command CmdA1 { emits Done }
  command CmdA2 { emits Done }
  command CmdB { emits Done }

  actor Operator { dispatches StartTop, StartA, StartB }

  on EventTop {
    triggers MixedPolicy
  }

  policy MixedPolicy {
    dispatches CmdTop
    on EventA when "path 1" {
      dispatches CmdA1
    }
    on EventA when "path 2" {
      dispatches CmdA2
    }
    on EventB {
      dispatches CmdB
    }
  }
}

scenario "top" {
  flow orders.StartTop by Operator -> succeeded {
    reaches orders.EventTop, orders.Done
  }
}

scenario "a" {
  flow orders.StartA by Operator -> succeeded {
    reaches orders.EventA, orders.Done
  }
}

scenario "b" {
  flow orders.StartB by Operator -> succeeded {
    reaches orders.EventB, orders.Done
  }
}
`
	ws := loadWorkspaceFromSource(t, "mixed_policy.choreo", src)

	t.Run("same_event_when_guards_allowed_without_metadata", func(t *testing.T) {
		t.Parallel()
		v1 := map[string]any{"eventVersion": 1}
		snap, err := choreo.Canonicalize([]choreo.RawNode{
			{ID: "t-c1", TraceID: "t1", FlowKey: "top", Actor: "Operator", BC: "orders", Kind: choreo.KindCommand, Name: "StartTop", Outcome: choreo.OutcomeSucceeded},
			{ID: "t-e1", ParentID: "t-c1", TraceID: "t1", FlowKey: "top", BC: "orders", Kind: choreo.KindEvent, Name: "EventTop", Outcome: choreo.OutcomeSucceeded, Metadata: v1},
			{ID: "t-p1", ParentID: "t-e1", TraceID: "t1", FlowKey: "top", BC: "orders", Kind: choreo.KindPolicy, Name: "MixedPolicy", Outcome: choreo.OutcomeSucceeded},
			{ID: "t-c2", ParentID: "t-p1", TraceID: "t1", FlowKey: "top", BC: "orders", Kind: choreo.KindCommand, Name: "CmdTop", Outcome: choreo.OutcomeSucceeded},
			{ID: "t-e2", ParentID: "t-c2", TraceID: "t1", FlowKey: "top", BC: "orders", Kind: choreo.KindEvent, Name: "Done", Outcome: choreo.OutcomeSucceeded, Metadata: v1},

			{ID: "a-c1", TraceID: "t2", FlowKey: "a", Actor: "Operator", BC: "orders", Kind: choreo.KindCommand, Name: "StartA", Outcome: choreo.OutcomeSucceeded},
			{ID: "a-e1", ParentID: "a-c1", TraceID: "t2", FlowKey: "a", BC: "orders", Kind: choreo.KindEvent, Name: "EventA", Outcome: choreo.OutcomeSucceeded, Metadata: v1},
			{ID: "a-p1", ParentID: "a-e1", TraceID: "t2", FlowKey: "a", BC: "orders", Kind: choreo.KindPolicy, Name: "MixedPolicy", Outcome: choreo.OutcomeSucceeded},
			{ID: "a-c2", ParentID: "a-p1", TraceID: "t2", FlowKey: "a", BC: "orders", Kind: choreo.KindCommand, Name: "CmdA1", Outcome: choreo.OutcomeSucceeded},
			{ID: "a-e2", ParentID: "a-c2", TraceID: "t2", FlowKey: "a", BC: "orders", Kind: choreo.KindEvent, Name: "Done", Outcome: choreo.OutcomeSucceeded, Metadata: v1},
			{ID: "a-p2", ParentID: "a-e1", TraceID: "t2", FlowKey: "a", BC: "orders", Kind: choreo.KindPolicy, Name: "MixedPolicy", Outcome: choreo.OutcomeSucceeded},
			{ID: "a-c3", ParentID: "a-p2", TraceID: "t2", FlowKey: "a", BC: "orders", Kind: choreo.KindCommand, Name: "CmdA2", Outcome: choreo.OutcomeSucceeded},
			{ID: "a-e3", ParentID: "a-c3", TraceID: "t2", FlowKey: "a", BC: "orders", Kind: choreo.KindEvent, Name: "Done", Outcome: choreo.OutcomeSucceeded, Metadata: v1},

			{ID: "b-c1", TraceID: "t3", FlowKey: "b", Actor: "Operator", BC: "orders", Kind: choreo.KindCommand, Name: "StartB", Outcome: choreo.OutcomeSucceeded},
			{ID: "b-e1", ParentID: "b-c1", TraceID: "t3", FlowKey: "b", BC: "orders", Kind: choreo.KindEvent, Name: "EventB", Outcome: choreo.OutcomeSucceeded, Metadata: v1},
			{ID: "b-p1", ParentID: "b-e1", TraceID: "t3", FlowKey: "b", BC: "orders", Kind: choreo.KindPolicy, Name: "MixedPolicy", Outcome: choreo.OutcomeSucceeded},
			{ID: "b-c2", ParentID: "b-p1", TraceID: "t3", FlowKey: "b", BC: "orders", Kind: choreo.KindCommand, Name: "CmdB", Outcome: choreo.OutcomeSucceeded},
			{ID: "b-e2", ParentID: "b-c2", TraceID: "t3", FlowKey: "b", BC: "orders", Kind: choreo.KindEvent, Name: "Done", Outcome: choreo.OutcomeSucceeded, Metadata: v1},
		})
		if err != nil {
			t.Fatalf("Canonicalize: %v", err)
		}
		rep, err := spec.Verify(ws, snap, spec.VerifyConfig{})
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		if !rep.OK {
			t.Fatalf("expected valid mixed policy trace to pass, got %+v", rep.Mismatches)
		}
	})

	t.Run("top_level_trigger_cannot_dispatch_event_rule_command", func(t *testing.T) {
		t.Parallel()
		snap, err := choreo.Canonicalize([]choreo.RawNode{
			{ID: "t-c1", TraceID: "t1", FlowKey: "top", Actor: "Operator", BC: "orders", Kind: choreo.KindCommand, Name: "StartTop", Outcome: choreo.OutcomeSucceeded},
			{ID: "t-e1", ParentID: "t-c1", TraceID: "t1", FlowKey: "top", BC: "orders", Kind: choreo.KindEvent, Name: "EventTop", Outcome: choreo.OutcomeSucceeded},
			{ID: "t-p1", ParentID: "t-e1", TraceID: "t1", FlowKey: "top", BC: "orders", Kind: choreo.KindPolicy, Name: "MixedPolicy", Outcome: choreo.OutcomeSucceeded},
			{ID: "t-c2", ParentID: "t-p1", TraceID: "t1", FlowKey: "top", BC: "orders", Kind: choreo.KindCommand, Name: "CmdA1", Outcome: choreo.OutcomeSucceeded},
		})
		if err != nil {
			t.Fatalf("Canonicalize: %v", err)
		}
		rep, err := spec.Verify(ws, snap, spec.VerifyConfig{AllowUnexercised: true})
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		var saw bool
		for _, mm := range rep.Mismatches {
			if mm.Kind == "undeclared-edge" && strings.Contains(mm.Element, "MixedPolicy -> orders:command:CmdA1") {
				saw = true
			}
		}
		if rep.OK || !saw {
			t.Fatalf("expected undeclared-edge for EventTop -> MixedPolicy -> CmdA1, got %+v", rep.Mismatches)
		}
	})

	t.Run("event_rule_cannot_dispatch_top_level_command", func(t *testing.T) {
		t.Parallel()
		snap, err := choreo.Canonicalize([]choreo.RawNode{
			{ID: "a-c1", TraceID: "t1", FlowKey: "a", Actor: "Operator", BC: "orders", Kind: choreo.KindCommand, Name: "StartA", Outcome: choreo.OutcomeSucceeded},
			{ID: "a-e1", ParentID: "a-c1", TraceID: "t1", FlowKey: "a", BC: "orders", Kind: choreo.KindEvent, Name: "EventA", Outcome: choreo.OutcomeSucceeded},
			{ID: "a-p1", ParentID: "a-e1", TraceID: "t1", FlowKey: "a", BC: "orders", Kind: choreo.KindPolicy, Name: "MixedPolicy", Outcome: choreo.OutcomeSucceeded},
			{ID: "a-c2", ParentID: "a-p1", TraceID: "t1", FlowKey: "a", BC: "orders", Kind: choreo.KindCommand, Name: "CmdTop", Outcome: choreo.OutcomeSucceeded},
		})
		if err != nil {
			t.Fatalf("Canonicalize: %v", err)
		}
		rep, err := spec.Verify(ws, snap, spec.VerifyConfig{AllowUnexercised: true})
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		var saw bool
		for _, mm := range rep.Mismatches {
			if mm.Kind == "undeclared-edge" && strings.Contains(mm.Element, "MixedPolicy -> orders:command:CmdTop") {
				saw = true
			}
		}
		if rep.OK || !saw {
			t.Fatalf("expected undeclared-edge for EventA -> MixedPolicy -> CmdTop, got %+v", rep.Mismatches)
		}
	})
}

func TestVerify_PolicyRuleSharedTargetReportsUnexercisedRule(t *testing.T) {
	t.Parallel()

	src := `context orders {
  event EventA v1
  event EventB v1
  event Done v1

  command StartA { emits EventA }
  command StartB { emits EventB }
  command CmdShared { emits Done }

  actor Operator { dispatches StartA, StartB }

  policy SharedTargetPolicy {
    on EventA {
      dispatches CmdShared
    }
    on EventB {
      dispatches CmdShared
    }
  }
}

scenario "a" {
  flow orders.StartA by Operator -> succeeded {
    reaches orders.EventA, orders.Done
  }
}

scenario "b" {
  flow orders.StartB by Operator -> succeeded {
    reaches orders.EventB
  }
}
`
	ws := loadWorkspaceFromSource(t, "shared_target.choreo", src)
	snap, err := choreo.Canonicalize([]choreo.RawNode{
		{ID: "a-c1", TraceID: "t1", FlowKey: "a", Actor: "Operator", BC: "orders", Kind: choreo.KindCommand, Name: "StartA", Outcome: choreo.OutcomeSucceeded},
		{ID: "a-e1", ParentID: "a-c1", TraceID: "t1", FlowKey: "a", BC: "orders", Kind: choreo.KindEvent, Name: "EventA", Outcome: choreo.OutcomeSucceeded},
		{ID: "a-p1", ParentID: "a-e1", TraceID: "t1", FlowKey: "a", BC: "orders", Kind: choreo.KindPolicy, Name: "SharedTargetPolicy", Outcome: choreo.OutcomeSucceeded},
		{ID: "a-c2", ParentID: "a-p1", TraceID: "t1", FlowKey: "a", BC: "orders", Kind: choreo.KindCommand, Name: "CmdShared", Outcome: choreo.OutcomeSucceeded},
		{ID: "a-e2", ParentID: "a-c2", TraceID: "t1", FlowKey: "a", BC: "orders", Kind: choreo.KindEvent, Name: "Done", Outcome: choreo.OutcomeSucceeded},

		{ID: "b-c1", TraceID: "t2", FlowKey: "b", Actor: "Operator", BC: "orders", Kind: choreo.KindCommand, Name: "StartB", Outcome: choreo.OutcomeSucceeded},
		{ID: "b-e1", ParentID: "b-c1", TraceID: "t2", FlowKey: "b", BC: "orders", Kind: choreo.KindEvent, Name: "EventB", Outcome: choreo.OutcomeSucceeded},
		{ID: "b-p1", ParentID: "b-e1", TraceID: "t2", FlowKey: "b", BC: "orders", Kind: choreo.KindPolicy, Name: "SharedTargetPolicy", Outcome: choreo.OutcomeSucceeded},
	})
	if err != nil {
		t.Fatalf("Canonicalize: %v", err)
	}
	rep, err := spec.Verify(ws, snap, spec.VerifyConfig{})
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	var sawMissingRule bool
	for _, mm := range rep.Mismatches {
		if mm.Kind == "missing-edge" && mm.Element == "pol:orders:SharedTargetPolicy (from evt:orders:EventB) -> cmd:orders:CmdShared" {
			sawMissingRule = true
		}
	}
	if rep.OK || !sawMissingRule {
		t.Fatalf("expected missing-edge for unexercised EventB rule targeting CmdShared, got %+v", rep.Mismatches)
	}
}
