package spec_test

import (
	"context"
	"strings"
	"testing"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/choreo/lint"
	"eventsalsa.dev/choreo/spec"
)

const dualCommandSpec = `actor Operator

context orders {
  aggregate Order

  contract orders.integration.cancel_requested.v1

  event OrderCreated v1 {
    aggregate Order
  }

  event OrderCanceled v1 {
    aggregate Order
  }

  event OrderReconciled v1 {
    aggregate Order
  }

  command CreateOrder public by Operator {
    aggregate Order
    emits OrderCreated
  }

  command CancelOrder public by Operator {
    aggregate Order
    emits OrderCanceled
  }

  command ReconcileOrder public by Operator {
    aggregate Order
    emits OrderReconciled
  }

  command InternalCleanup {
    aggregate Order
    emits OrderCanceled
  }

  command PurePublicCommand public by Operator {
    aggregate Order
    emits OrderCreated
  }

  on OrderCreated {
    publishes orders.integration.cancel_requested.v1 via "CancelRequested Outbound ACL"
  }

  policy ReconcilePolicy {
    on OrderCreated {
      dispatches ReconcileOrder
    }
  }

  policy EscalationPolicy {
    on OrderCreated {
      dispatches CancelOrder
    }
    on contract orders.integration.cancel_requested.v1 via "CancelRequested Inbound ACL" {
      dispatches InternalCleanup
    }
  }
}

scenario "auto-escalation" {
  flow orders.CreateOrder by Operator -> succeeded {
    reaches orders.OrderCreated, orders.OrderCanceled, orders.OrderReconciled
    publishes orders.integration.cancel_requested.v1
  }
}

scenario "direct-cancel" {
  flow orders.CancelOrder by Operator -> succeeded {
    reaches orders.OrderCanceled
  }
}

scenario "direct-reconcile" {
  flow orders.ReconcileOrder by Operator -> succeeded {
    reaches orders.OrderReconciled
  }
}

scenario "pure-public" {
  flow orders.PurePublicCommand by Operator -> succeeded {
    reaches orders.OrderCreated
  }
}
`

func parseDualCommandWorkspace(t *testing.T, src string) *spec.Workspace {
	t.Helper()
	f, diags := spec.ParseFile("dual.choreo", []byte(src))
	if len(diags) > 0 {
		t.Fatalf("unexpected parse diagnostics: %+v", diags)
	}
	ws := spec.MergeFiles("", f)
	if lintDiags := lint.Analyze(ws, lint.Config{}); len(lintDiags) > 0 {
		t.Fatalf("unexpected lint diagnostics: %+v", lintDiags)
	}
	return ws
}

func recordDualCommandLiveSnapshot(t *testing.T) *choreo.Snapshot {
	t.Helper()
	rec := choreo.NewRecorder()
	bc := rec.BoundedContext("orders")

	// 1. Auto-escalation flow: CreateOrder (public) -> OrderCreated
	//    -> { EscalationPolicy -> CancelOrder (internal!), ReconcilePolicy -> ReconcileOrder (internal!), outbound/inbound ACL -> InternalCleanup }
	ctxAuto := choreo.WithFlowKey(context.Background(), "auto-escalation")
	if err := bc.RunInStep(ctxAuto, &choreo.Step{
		Kind:          choreo.KindCommand,
		Name:          "CreateOrder",
		Actor:         "Operator",
		PublicCommand: true,
	}, func(cmdCtx context.Context) error {
		evCtx, _ := bc.RecordStepCtx(cmdCtx, &choreo.Step{Kind: choreo.KindEvent, Name: "OrderCreated"})

		// Policy subscribing directly to OrderCreated dispatching dual-mode public command CancelOrder internally.
		polCtx, _ := bc.RecordStepCtx(evCtx, &choreo.Step{Kind: choreo.KindPolicy, Name: "EscalationPolicy"})
		cancelCtx, _ := bc.RecordStepCtx(polCtx, &choreo.Step{Kind: choreo.KindCommand, Name: "CancelOrder"})
		bc.RecordStep(cancelCtx, &choreo.Step{Kind: choreo.KindEvent, Name: "OrderCanceled"})

		// Policy subscribing directly to OrderCreated dispatching dual-mode public command ReconcileOrder internally.
		recPolCtx, _ := bc.RecordStepCtx(evCtx, &choreo.Step{Kind: choreo.KindPolicy, Name: "ReconcilePolicy"})
		recCtx, _ := bc.RecordStepCtx(recPolCtx, &choreo.Step{Kind: choreo.KindCommand, Name: "ReconcileOrder"})
		bc.RecordStep(recCtx, &choreo.Step{Kind: choreo.KindEvent, Name: "OrderReconciled"})

		// Outbound relay (WithReactorAsRelay pass-through) publishing contract directly from event
		// -> inbound ACL -> EscalationPolicy dispatching internal command.
		outCtx, _ := bc.RecordStepCtx(evCtx, &choreo.Step{
			Kind:         choreo.KindBoundary,
			BoundaryRole: choreo.BoundaryOutboundACL,
			Name:         "CancelRequested Outbound ACL",
			Contract:     "orders.integration.cancel_requested.v1",
		})
		ieCtx, _ := bc.RecordStepCtx(outCtx, &choreo.Step{
			Kind:         choreo.KindBoundary,
			BoundaryRole: choreo.BoundaryIntegrationEvent,
			Name:         "CancelRequested v1",
			Contract:     "orders.integration.cancel_requested.v1",
		})
		inCtx, _ := bc.RecordStepCtx(ieCtx, &choreo.Step{
			Kind:         choreo.KindBoundary,
			BoundaryRole: choreo.BoundaryInboundACL,
			Name:         "CancelRequested Inbound ACL",
			Contract:     "orders.integration.cancel_requested.v1",
		})
		inPolCtx, _ := bc.RecordStepCtx(inCtx, &choreo.Step{Kind: choreo.KindPolicy, Name: "EscalationPolicy"})
		cleanCtx, _ := bc.RecordStepCtx(inPolCtx, &choreo.Step{Kind: choreo.KindCommand, Name: "InternalCleanup"})
		bc.RecordStep(cleanCtx, &choreo.Step{Kind: choreo.KindEvent, Name: "OrderCanceled"})
		return nil
	}); err != nil {
		t.Fatalf("auto-escalation RunInStep: %v", err)
	}

	// 2. Direct public executions of dual-mode commands + pure public command.
	for _, flow := range []struct {
		key string
		cmd string
		evt string
	}{
		{key: "direct-cancel", cmd: "CancelOrder", evt: "OrderCanceled"},
		{key: "direct-reconcile", cmd: "ReconcileOrder", evt: "OrderReconciled"},
		{key: "pure-public", cmd: "PurePublicCommand", evt: "OrderCreated"},
	} {
		ctx := choreo.WithFlowKey(context.Background(), flow.key)
		if err := bc.RunInStep(ctx, &choreo.Step{
			Kind:  choreo.KindCommand,
			Name:  flow.cmd,
			Actor: "Operator",
		}, func(cmdCtx context.Context) error {
			bc.RecordStep(cmdCtx, &choreo.Step{Kind: choreo.KindEvent, Name: flow.evt})
			return nil
		}); err != nil {
			t.Fatalf("%s RunInStep: %v", flow.key, err)
		}
	}

	snap, err := rec.Compile()
	if err != nil {
		t.Fatalf("rec.Compile: %v", err)
	}
	return snap
}

func TestVerify_DualPublicAndPolicyCommands_CompiledAndLive(t *testing.T) {
	t.Parallel()

	ws := parseDualCommandWorkspace(t, dualCommandSpec)

	compiledSnap, err := spec.CompileSnapshot(ws)
	if err != nil {
		t.Fatalf("CompileSnapshot: %v", err)
	}
	compiledReport, err := spec.Verify(ws, compiledSnap, spec.VerifyConfig{})
	if err != nil {
		t.Fatalf("Verify compiled snapshot: %v", err)
	}
	if !compiledReport.OK || len(compiledReport.Mismatches) != 0 {
		t.Fatalf("expected compiled dual-command snapshot to verify cleanly, got %+v", compiledReport.Mismatches)
	}

	liveSnap := recordDualCommandLiveSnapshot(t)
	liveReport, err := spec.Verify(ws, liveSnap, spec.VerifyConfig{})
	if err != nil {
		t.Fatalf("Verify live snapshot: %v", err)
	}
	if !liveReport.OK || len(liveReport.Mismatches) != 0 {
		t.Fatalf("expected live dual-command snapshot to verify cleanly, got %+v", liveReport.Mismatches)
	}
}

func TestVerify_DualCommand_ContractRuleDispatchesPublicCommand(t *testing.T) {
	t.Parallel()

	src := `actor Operator

context ordering {
  contract ordering.integration.order_placed.v1
  event OrderPlaced v1
  command PlaceOrder public by Operator {
    emits OrderPlaced
  }
  on OrderPlaced {
    publishes ordering.integration.order_placed.v1
  }
}

context payments {
  event PaymentCaptured v1
  command CollectPayment public by Operator {
    emits PaymentCaptured
  }
  policy CollectionPolicy {
    on contract ordering.integration.order_placed.v1 {
      dispatches CollectPayment
    }
  }
}

scenario "order-and-collect" {
  flow ordering.PlaceOrder by Operator -> succeeded {
    reaches ordering.OrderPlaced, payments.PaymentCaptured
    publishes ordering.integration.order_placed.v1
  }
}
`
	ws := parseDualCommandWorkspace(t, src)
	compiledSnap, err := spec.CompileSnapshot(ws)
	if err != nil {
		t.Fatalf("CompileSnapshot: %v", err)
	}
	report, err := spec.Verify(ws, compiledSnap, spec.VerifyConfig{})
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if !report.OK {
		t.Fatalf("expected cross-BC contract dispatch of public command to verify cleanly, got %+v", report.Mismatches)
	}
}

func TestVerify_DualCommandStrictChecksPreserved(t *testing.T) {
	t.Parallel()

	ws := parseDualCommandWorkspace(t, dualCommandSpec)
	baseLive := recordDualCommandLiveSnapshot(t)

	cloneSnap := func(s *choreo.Snapshot) *choreo.Snapshot {
		cp := *s
		cp.Nodes = append([]choreo.Node(nil), s.Nodes...)
		cp.Edges = append([]choreo.Edge(nil), s.Edges...)
		cp.Flows = append([]choreo.Flow(nil), s.Flows...)
		return &cp
	}

	hasMismatch := func(rep *spec.VerifyReport, kind, substr string) bool {
		for _, mm := range rep.Mismatches {
			if mm.Kind == kind && (substr == "" || strings.Contains(mm.Element, substr) || strings.Contains(mm.Detail, substr)) {
				return true
			}
		}
		return false
	}

	t.Run("public_execution_missing_actor_fails", func(t *testing.T) {
		t.Parallel()
		snap := cloneSnap(baseLive)
		for i := range snap.Nodes {
			if snap.Nodes[i].Name == "CancelOrder" && snap.Nodes[i].PublicCommand {
				snap.Nodes[i].Actor = ""
				snap.Nodes[i].Actors = nil
			}
		}
		rep, err := spec.Verify(ws, snap, spec.VerifyConfig{})
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		if rep.OK || !hasMismatch(rep, "actor-mismatch", "CancelOrder") {
			t.Fatalf("expected actor-mismatch on public CancelOrder without actor, got %+v", rep.Mismatches)
		}
	})

	t.Run("public_execution_wrong_actor_fails", func(t *testing.T) {
		t.Parallel()
		snap := cloneSnap(baseLive)
		for i := range snap.Nodes {
			if snap.Nodes[i].Name == "CancelOrder" && snap.Nodes[i].PublicCommand {
				snap.Nodes[i].Actor = "Intruder"
			}
		}
		rep, err := spec.Verify(ws, snap, spec.VerifyConfig{})
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		if rep.OK || !hasMismatch(rep, "actor-mismatch", "Intruder") {
			t.Fatalf("expected actor-mismatch on wrong actor, got %+v", rep.Mismatches)
		}
	})

	t.Run("with_public_commands_on_downstream_policy_trips_actor_mismatch", func(t *testing.T) {
		t.Parallel()
		snap := cloneSnap(baseLive)
		for i := range snap.Nodes {
			if snap.Nodes[i].Name == "CancelOrder" && !snap.Nodes[i].PublicCommand {
				// Simulate misconfigured WithPublicCommands() on a shared bus: PublicCommand=true with Actor="".
				snap.Nodes[i].PublicCommand = true
			}
		}
		rep, err := spec.Verify(ws, snap, spec.VerifyConfig{})
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		if rep.OK || !hasMismatch(rep, "actor-mismatch", "CancelOrder") {
			t.Fatalf("expected actor-mismatch when downstream command forced PublicCommand=true without actor, got %+v", rep.Mismatches)
		}
	})

	t.Run("internal_only_command_executed_publicly_fails", func(t *testing.T) {
		t.Parallel()
		snap := cloneSnap(baseLive)
		snap.Nodes = append(snap.Nodes, choreo.Node{
			ID:            "illegal-pub-internal",
			TraceID:       "trace-x",
			FlowKey:       "auto-escalation",
			BC:            "orders",
			Kind:          choreo.KindCommand,
			Name:          "InternalCleanup",
			PublicCommand: true,
		})
		rep, err := spec.Verify(ws, snap, spec.VerifyConfig{})
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		if rep.OK || !hasMismatch(rep, "undeclared-node", "InternalCleanup") {
			t.Fatalf("expected undeclared-node for internal command exposed publicly, got %+v", rep.Mismatches)
		}
	})

	t.Run("public_command_without_policy_executed_internally_fails", func(t *testing.T) {
		t.Parallel()
		snap := cloneSnap(baseLive)
		var polID string
		for _, n := range snap.Nodes {
			if n.Kind == choreo.KindPolicy && n.Name == "EscalationPolicy" {
				polID = n.ID
				break
			}
		}
		snap.Nodes = append(snap.Nodes, choreo.Node{
			ID:            "illegal-internal-pure-pub",
			ParentID:      polID,
			TraceID:       "trace-x",
			FlowKey:       "auto-escalation",
			BC:            "orders",
			Kind:          choreo.KindCommand,
			Name:          "PurePublicCommand",
			PublicCommand: false,
		})
		snap.Edges = append(snap.Edges, choreo.Edge{
			From:    polID,
			To:      "illegal-internal-pure-pub",
			TraceID: "trace-x",
		})
		rep, err := spec.Verify(ws, snap, spec.VerifyConfig{})
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		if rep.OK || !hasMismatch(rep, "undeclared-node", "PurePublicCommand") {
			t.Fatalf("expected failure for internal execution of public-only command, got %+v", rep.Mismatches)
		}
	})

	t.Run("dual_command_dispatched_by_undeclared_source_fails_edge_check", func(t *testing.T) {
		t.Parallel()
		snap := cloneSnap(baseLive)
		var polID string
		for _, n := range snap.Nodes {
			if n.Kind == choreo.KindPolicy && n.Name == "ReconcilePolicy" {
				polID = n.ID
				break
			}
		}
		// ReconcilePolicy dispatches ReconcileOrder, NOT CancelOrder.
		snap.Nodes = append(snap.Nodes, choreo.Node{
			ID:            "wrong-parent-cancel",
			ParentID:      polID,
			TraceID:       "trace-x",
			FlowKey:       "auto-escalation",
			BC:            "orders",
			Kind:          choreo.KindCommand,
			Name:          "CancelOrder",
			PublicCommand: false,
		})
		snap.Edges = append(snap.Edges, choreo.Edge{
			From:    polID,
			To:      "wrong-parent-cancel",
			TraceID: "trace-x",
		})
		rep, err := spec.Verify(ws, snap, spec.VerifyConfig{})
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		if rep.OK || !hasMismatch(rep, "undeclared-edge", "CancelOrder") {
			t.Fatalf("expected undeclared-edge for wrong upstream dispatch of dual command, got %+v", rep.Mismatches)
		}
	})

	t.Run("dual_command_unparented_root_with_public_false_fails", func(t *testing.T) {
		t.Parallel()
		snap := cloneSnap(baseLive)
		snap.Nodes = append(snap.Nodes, choreo.Node{
			ID:            "forged-root-nonpublic",
			TraceID:       "trace-x",
			FlowKey:       "direct-cancel",
			BC:            "orders",
			Kind:          choreo.KindCommand,
			Name:          "CancelOrder",
			PublicCommand: false,
		})
		rep, err := spec.Verify(ws, snap, spec.VerifyConfig{})
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		if rep.OK || !hasMismatch(rep, "undeclared-node", "CancelOrder") {
			t.Fatalf("expected undeclared-node for unparented PublicCommand=false dual command, got %+v", rep.Mismatches)
		}
	})

	t.Run("unexercised_dual_command_reports_single_missing_node", func(t *testing.T) {
		t.Parallel()
		emptySnap := &choreo.Snapshot{Version: choreo.SnapshotVersion}
		rep, err := spec.Verify(ws, emptySnap, spec.VerifyConfig{})
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		count := 0
		for _, mm := range rep.Mismatches {
			if mm.Kind == "missing-node" && mm.Element == "command CancelOrder" {
				count++
			}
		}
		if count != 1 {
			t.Fatalf("expected exactly 1 missing-node for command CancelOrder, got %d in %+v", count, rep.Mismatches)
		}
	})

	t.Run("public_only_exercised_missing_policy_edge_reports_missing_edge", func(t *testing.T) {
		t.Parallel()
		rec := choreo.NewRecorder()
		bc := rec.BoundedContext("orders")
		for _, flow := range []struct {
			key string
			cmd string
			evt string
		}{
			{key: "direct-cancel", cmd: "CancelOrder", evt: "OrderCanceled"},
			{key: "direct-reconcile", cmd: "ReconcileOrder", evt: "OrderReconciled"},
			{key: "pure-public", cmd: "PurePublicCommand", evt: "OrderCreated"},
		} {
			ctx := choreo.WithFlowKey(context.Background(), flow.key)
			if err := bc.RunInStep(ctx, &choreo.Step{
				Kind:  choreo.KindCommand,
				Name:  flow.cmd,
				Actor: "Operator",
			}, func(cmdCtx context.Context) error {
				bc.RecordStep(cmdCtx, &choreo.Step{Kind: choreo.KindEvent, Name: flow.evt})
				return nil
			}); err != nil {
				t.Fatalf("%s RunInStep: %v", flow.key, err)
			}
		}
		partialSnap, err := rec.Compile()
		if err != nil {
			t.Fatalf("rec.Compile: %v", err)
		}
		rep, err := spec.Verify(ws, partialSnap, spec.VerifyConfig{})
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		if rep.OK || !hasMismatch(rep, "missing-edge", "EscalationPolicy -> cmd:orders:CancelOrder") {
			t.Fatalf("expected missing-edge for unexercised policy -> dual command edge, got %+v", rep.Mismatches)
		}
	})
}
