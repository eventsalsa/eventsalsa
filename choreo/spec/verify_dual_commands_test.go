package spec_test

import (
	"context"
	"strings"
	"testing"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/choreo/lint"
	"eventsalsa.dev/choreo/spec"
)

const dualCommandSpec = `context orders {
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

  command CreateOrder {
    aggregate Order
    emits OrderCreated
  }

  command CancelOrder {
    aggregate Order
    emits OrderCanceled
  }

  command ReconcileOrder {
    aggregate Order
    emits OrderReconciled
  }

  command InternalCleanup {
    aggregate Order
    emits OrderCanceled
  }

  command PureEntryCommand {
    aggregate Order
    emits OrderCreated
  }

  actor Operator {
    dispatches CreateOrder, CancelOrder, ReconcileOrder, PureEntryCommand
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

scenario "pure-entry" {
  flow orders.PureEntryCommand by Operator -> succeeded {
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
		Kind:  choreo.KindCommand,
		Name:  "CreateOrder",
		Actor: "Operator",
	}, func(cmdCtx context.Context) error {
		evCtx, _ := bc.RecordStepCtx(cmdCtx, &choreo.Step{Kind: choreo.KindEvent, Name: "OrderCreated", Metadata: map[string]any{"eventVersion": 1}})

		// Policy subscribing directly to OrderCreated dispatching dual-mode public command CancelOrder internally.
		polCtx, _ := bc.RecordStepCtx(evCtx, &choreo.Step{Kind: choreo.KindPolicy, Name: "EscalationPolicy"})
		cancelCtx, _ := bc.RecordStepCtx(polCtx, &choreo.Step{Kind: choreo.KindCommand, Name: "CancelOrder"})
		bc.RecordStep(cancelCtx, &choreo.Step{Kind: choreo.KindEvent, Name: "OrderCanceled", Metadata: map[string]any{"eventVersion": 1}})

		// Policy subscribing directly to OrderCreated dispatching dual-mode public command ReconcileOrder internally.
		recPolCtx, _ := bc.RecordStepCtx(evCtx, &choreo.Step{Kind: choreo.KindPolicy, Name: "ReconcilePolicy"})
		recCtx, _ := bc.RecordStepCtx(recPolCtx, &choreo.Step{Kind: choreo.KindCommand, Name: "ReconcileOrder"})
		bc.RecordStep(recCtx, &choreo.Step{Kind: choreo.KindEvent, Name: "OrderReconciled", Metadata: map[string]any{"eventVersion": 1}})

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
		bc.RecordStep(cleanCtx, &choreo.Step{Kind: choreo.KindEvent, Name: "OrderCanceled", Metadata: map[string]any{"eventVersion": 1}})
		return nil
	}); err != nil {
		t.Fatalf("auto-escalation RunInStep: %v", err)
	}

	// 2. Direct entry executions of dual-mode commands + pure entry command.
	for _, flow := range []struct {
		key string
		cmd string
		evt string
	}{
		{key: "direct-cancel", cmd: "CancelOrder", evt: "OrderCanceled"},
		{key: "direct-reconcile", cmd: "ReconcileOrder", evt: "OrderReconciled"},
		{key: "pure-entry", cmd: "PureEntryCommand", evt: "OrderCreated"},
	} {
		ctx := choreo.WithFlowKey(context.Background(), flow.key)
		if err := bc.RunInStep(ctx, &choreo.Step{
			Kind:  choreo.KindCommand,
			Name:  flow.cmd,
			Actor: "Operator",
		}, func(cmdCtx context.Context) error {
			bc.RecordStep(cmdCtx, &choreo.Step{Kind: choreo.KindEvent, Name: flow.evt, Metadata: map[string]any{"eventVersion": 1}})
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

	src := `context ordering {
  contract ordering.integration.order_placed.v1
  event OrderPlaced v1
  command PlaceOrder {
    emits OrderPlaced
  }
  actor Operator {
    dispatches PlaceOrder
  }
  on OrderPlaced {
    publishes ordering.integration.order_placed.v1 via "OrderPlaced Outbound ACL"
  }
}

context payments {
  event PaymentCaptured v1
  command CollectPayment {
    emits PaymentCaptured
  }
  actor Operator {
    dispatches CollectPayment
  }
  policy CollectionPolicy {
    on contract ordering.integration.order_placed.v1 via "OrderPlaced Inbound ACL" {
      dispatches CollectPayment
    }
  }
}

scenario "order-and-collect" {
  flow ordering.PlaceOrder by Operator -> succeeded {
    reaches ordering.OrderPlaced, payments.PaymentCaptured
    publishes ordering.integration.order_placed.v1
  }
  flow payments.CollectPayment by Operator -> succeeded {
    reaches payments.PaymentCaptured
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

	t.Run("entry_execution_missing_actor_fails", func(t *testing.T) {
		t.Parallel()
		snap := cloneSnap(baseLive)
		for i := range snap.Nodes {
			if snap.Nodes[i].Name == "CancelOrder" && snap.Nodes[i].ParentID == "" {
				snap.Nodes[i].Actor = ""
				snap.Nodes[i].Actors = nil
			}
		}
		rep, err := spec.Verify(ws, snap, spec.VerifyConfig{})
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		if rep.OK || !hasMismatch(rep, "actor-mismatch", "CancelOrder") {
			t.Fatalf("expected actor-mismatch on entry CancelOrder without actor, got %+v", rep.Mismatches)
		}
	})

	t.Run("entry_execution_wrong_actor_fails", func(t *testing.T) {
		t.Parallel()
		snap := cloneSnap(baseLive)
		for i := range snap.Nodes {
			if snap.Nodes[i].Name == "CancelOrder" && snap.Nodes[i].ParentID == "" {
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

	t.Run("policy_only_command_executed_as_root_fails", func(t *testing.T) {
		t.Parallel()
		snap := cloneSnap(baseLive)
		snap.Nodes = append(snap.Nodes, choreo.Node{
			ID:      "illegal-root-internal",
			TraceID: "trace-x",
			FlowKey: "auto-escalation",
			BC:      "orders",
			Kind:    choreo.KindCommand,
			Name:    "InternalCleanup",
		})
		rep, err := spec.Verify(ws, snap, spec.VerifyConfig{})
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		if rep.OK || !hasMismatch(rep, "undeclared-node", "InternalCleanup") {
			t.Fatalf("expected undeclared-node for policy-only command executed as root, got %+v", rep.Mismatches)
		}
	})

	t.Run("entry_command_without_policy_executed_internally_fails", func(t *testing.T) {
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
			ID:       "illegal-internal-pure-entry",
			ParentID: polID,
			TraceID:  "trace-x",
			FlowKey:  "auto-escalation",
			BC:       "orders",
			Kind:     choreo.KindCommand,
			Name:     "PureEntryCommand",
		})
		snap.Edges = append(snap.Edges, choreo.Edge{
			From:    polID,
			To:      "illegal-internal-pure-entry",
			TraceID: "trace-x",
		})
		rep, err := spec.Verify(ws, snap, spec.VerifyConfig{})
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		if rep.OK || !hasMismatch(rep, "undeclared-node", "PureEntryCommand") {
			t.Fatalf("expected failure for internal execution of entry-only command, got %+v", rep.Mismatches)
		}
	})

	t.Run("dual_command_dispatched_by_undeclared_source_fails_edge_check", func(t *testing.T) {
		t.Parallel()
		snap := cloneSnap(baseLive)
		var polID, polTraceID string
		for _, n := range snap.Nodes {
			if n.Kind == choreo.KindPolicy && n.Name == "ReconcilePolicy" {
				polID = n.ID
				polTraceID = n.TraceID
				break
			}
		}
		// ReconcilePolicy dispatches ReconcileOrder, NOT CancelOrder.
		snap.Nodes = append(snap.Nodes, choreo.Node{
			ID:       "wrong-parent-cancel",
			ParentID: polID,
			TraceID:  polTraceID,
			FlowKey:  "auto-escalation",
			BC:       "orders",
			Kind:     choreo.KindCommand,
			Name:     "CancelOrder",
		})
		snap.Edges = append(snap.Edges, choreo.Edge{
			From:    polID,
			To:      "wrong-parent-cancel",
			TraceID: polTraceID,
		})
		rep, err := spec.Verify(ws, snap, spec.VerifyConfig{})
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		if rep.OK || !hasMismatch(rep, "undeclared-edge", "CancelOrder") {
			t.Fatalf("expected undeclared-edge for wrong upstream dispatch of dual command, got %+v", rep.Mismatches)
		}
	})

	t.Run("entry_command_actor_plus_external_plus_policy", func(t *testing.T) {
		t.Parallel()
		src := `context orders {
  event OrderCanceled v1
  event OrderExpired v1
  command CancelOrder { emits OrderCanceled }
  command ExpireOrder { emits OrderExpired }
  actor Customer { dispatches CancelOrder }
  actor Scheduler { dispatches ExpireOrder }
  external Stripe {
    dispatches CancelOrder via "Stripe Cancel ACL"
  }
  external BareWebhook {
    dispatches CancelOrder via "BareWebhook Inbound ACL"
  }
  external BankGateway
  policy ExpiryPolicy {
    on OrderExpired {
      dispatches CancelOrder
      calls BankGateway via "BankGateway Outbound ACL"
    }
  }
}
scenario "by-customer" {
  flow orders.CancelOrder by Customer -> succeeded { reaches orders.OrderCanceled }
}
scenario "from-stripe" {
  flow orders.CancelOrder from Stripe -> succeeded { reaches orders.OrderCanceled }
}
scenario "from-bare-webhook" {
  flow orders.CancelOrder from BareWebhook -> succeeded { reaches orders.OrderCanceled }
}
scenario "from-policy" {
  flow orders.ExpireOrder by Scheduler -> succeeded {
    reaches orders.OrderExpired, orders.OrderCanceled
    calls BankGateway
  }
}
`
		triWS := parseDualCommandWorkspace(t, src)
		compiled, err := spec.CompileSnapshot(triWS)
		if err != nil {
			t.Fatalf("CompileSnapshot: %v", err)
		}
		var sawStripeACL, sawWebhookACL bool
		for _, n := range compiled.Nodes {
			if n.Kind == choreo.KindBoundary && n.BoundaryRole == choreo.BoundaryInboundACL {
				if n.Name == "Stripe Cancel ACL" {
					sawStripeACL = true
				}
				if n.Name == "BareWebhook Inbound ACL" {
					sawWebhookACL = true
				}
			}
		}
		if !sawStripeACL || !sawWebhookACL {
			t.Fatalf("expected explicit inbound ACL labels (stripe=%t webhook=%t)", sawStripeACL, sawWebhookACL)
		}
		rep, err := spec.Verify(triWS, compiled, spec.VerifyConfig{})
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		if !rep.OK {
			t.Fatalf("expected actor+external+policy command to verify cleanly, got %+v", rep.Mismatches)
		}

		// Entry execution missing both actor and external must fail verification.
		missingInit := cloneSnap(compiled)
		for i := range missingInit.Nodes {
			if missingInit.Nodes[i].Name == "CancelOrder" && missingInit.Nodes[i].ParentID == "" {
				missingInit.Nodes[i].Actor = ""
				missingInit.Nodes[i].Actors = nil
				missingInit.Nodes[i].External = ""
				missingInit.Nodes[i].Externals = nil
			}
		}
		missRep, err := spec.Verify(triWS, missingInit, spec.VerifyConfig{})
		if err != nil {
			t.Fatalf("Verify missingInit: %v", err)
		}
		if missRep.OK || !hasMismatch(missRep, "actor-mismatch", "CancelOrder") {
			t.Fatalf("expected actor-mismatch when actor+external entry records neither, got %+v", missRep.Mismatches)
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

	t.Run("entry_only_exercised_missing_policy_edge_reports_missing_edge", func(t *testing.T) {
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
			{key: "pure-entry", cmd: "PureEntryCommand", evt: "OrderCreated"},
		} {
			ctx := choreo.WithFlowKey(context.Background(), flow.key)
			if err := bc.RunInStep(ctx, &choreo.Step{
				Kind:  choreo.KindCommand,
				Name:  flow.cmd,
				Actor: "Operator",
			}, func(cmdCtx context.Context) error {
				bc.RecordStep(cmdCtx, &choreo.Step{Kind: choreo.KindEvent, Name: flow.evt, Metadata: map[string]any{"eventVersion": 1}})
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
