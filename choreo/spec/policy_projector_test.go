package spec_test

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/choreo/spec"
)

func TestSpec_ProjectionOnAndPolicyEventRulesRoundTripCompileAndVerify(t *testing.T) {
	t.Parallel()

	orderingSrc := `context ordering {
  aggregate Order

  contract ordering.integration.order_placed.v1 {
    name "OrderPlaced v1"
  }

  projection OrderSummary {
    table "ordering.order_summaries"
    delivery inline
    operation "upsert"
    on OrderPlaced
  }

  projection AsyncAnalytics {
    table "ordering.async_analytics"
    delivery async
    on OrderPlaced, OrderCancelled
  }

  event OrderPlaced v1 {
    aggregate Order
  }

  event OrderCancelled v1 {
    aggregate Order
  }

  event AuditLogged v1 {
    aggregate Order
  }

  command PlaceOrder {
    aggregate Order
    emits OrderPlaced
  }

  command CancelOrder {
    aggregate Order
    emits OrderCancelled
  }

  command RecordAudit {
    aggregate Order
    emits AuditLogged
  }

  actor Customer {
    dispatches PlaceOrder
  }

  on OrderPlaced {
    publishes ordering.integration.order_placed.v1 via "OrderPlaced Outbound ACL"
    triggers EscalateOrderPolicy
  }

  policy EscalateOrderPolicy {
    dispatches CancelOrder
  }

  policy OrderAuditPolicy {
    on OrderCancelled {
      dispatches RecordAudit
    }
  }
}

scenario "place-order" {
  flow ordering.PlaceOrder by Customer -> succeeded {
    reaches ordering.OrderPlaced, ordering.OrderCancelled, ordering.AuditLogged
    publishes ordering.integration.order_placed.v1
  }
}
`

	f, diags := spec.ParseFile("ordering.choreo", []byte(orderingSrc))
	for _, d := range diags {
		if d.Severity == spec.SeverityError {
			t.Fatalf("unexpected parse errors: %+v", diags)
		}
	}

	formatted, fmtErr := spec.FormatSource("ordering.choreo", []byte(orderingSrc))
	if fmtErr != nil {
		t.Fatalf("FormatSource: %v", fmtErr)
	}
	if !strings.Contains(string(formatted), "policy OrderAuditPolicy {") ||
		!strings.Contains(string(formatted), "    on OrderCancelled {") ||
		!strings.Contains(string(formatted), "on OrderPlaced, OrderCancelled") {
		t.Fatalf("formatted spec missing expected policy/projection syntax:\n%s", formatted)
	}
	formattedAgain, err := spec.FormatSource("ordering.choreo", formatted)
	if err != nil {
		t.Fatalf("FormatSource second pass: %v", err)
	}
	if !bytes.Equal(formatted, formattedAgain) {
		t.Fatalf("formatter not idempotent:\nfirst:\n%s\nsecond:\n%s", formatted, formattedAgain)
	}

	ws := spec.MergeFiles("", f)
	snap, err := spec.CompileSnapshot(ws)
	if err != nil {
		t.Fatalf("CompileSnapshot: %v", err)
	}

	byKindName := make(map[string]choreo.Node, len(snap.Nodes))
	for _, n := range snap.Nodes {
		byKindName[string(n.Kind)+":"+n.Name] = n
	}

	inlineProj, ok := byKindName["projection:OrderSummary"]
	if !ok || inlineProj.Delivery != choreo.DeliveryInline {
		t.Fatalf("OrderSummary = %+v, want KindProjection inline", inlineProj)
	}
	asyncProj, ok := byKindName["projection:AsyncAnalytics"]
	if !ok || asyncProj.Delivery != choreo.DeliveryAsync {
		t.Fatalf("AsyncAnalytics = %+v, want KindProjection async", asyncProj)
	}
	escPolicy, ok := byKindName["policy:EscalateOrderPolicy"]
	if !ok || escPolicy.Kind != choreo.KindPolicy {
		t.Fatalf("EscalateOrderPolicy = %+v, want KindPolicy", escPolicy)
	}
	auditPolicy, ok := byKindName["policy:OrderAuditPolicy"]
	if !ok || auditPolicy.Kind != choreo.KindPolicy {
		t.Fatalf("OrderAuditPolicy = %+v, want KindPolicy", auditPolicy)
	}

	report, err := spec.Verify(ws, snap, spec.VerifyConfig{})
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if !report.OK {
		t.Fatalf("expected clean verification, got mismatches: %+v", report.Mismatches)
	}

	// Drift in projection delivery is caught by Verify.
	drifted := *snap
	drifted.Nodes = slices.Clone(snap.Nodes)
	for i := range drifted.Nodes {
		if drifted.Nodes[i].Kind == choreo.KindProjection && drifted.Nodes[i].Name == "OrderSummary" {
			drifted.Nodes[i].Delivery = choreo.DeliveryAsync
		}
	}
	driftReport, err := spec.Verify(ws, &drifted, spec.VerifyConfig{})
	if err != nil {
		t.Fatalf("Verify drifted: %v", err)
	}
	if driftReport.OK {
		t.Fatal("expected delivery-mismatch on drifted snapshot")
	}
	var sawDelivery bool
	for _, m := range driftReport.Mismatches {
		if m.Kind == "delivery-mismatch" {
			sawDelivery = true
		}
	}
	if !sawDelivery {
		t.Fatalf("mismatches = %+v, want delivery-mismatch", driftReport.Mismatches)
	}
}

func TestCompileSnapshot_DeduplicatesRedundantReactionProjection(t *testing.T) {
	t.Parallel()

	src := `context treasury {
  contract treasury.integration.expense_submitted.v1
  projection ExpenseBoard {
    on ExpenseSubmitted
  }
  event ExpenseSubmitted v1
  command SubmitExpense {
    emits ExpenseSubmitted
  }
  actor Clerk {
    dispatches SubmitExpense
  }
  on ExpenseSubmitted {
    projects ExpenseBoard
    publishes treasury.integration.expense_submitted.v1 via "ExpenseSubmitted Outbound ACL"
  }
}

scenario "submit" {
  flow treasury.SubmitExpense by Clerk -> succeeded {
    reaches treasury.ExpenseSubmitted
  }
}
`
	f, diags := spec.ParseFile("treasury.choreo", []byte(src))
	if len(diags) > 0 {
		t.Fatalf("unexpected parse diags: %+v", diags)
	}
	ws := spec.MergeFiles("", f)
	snap, err := spec.CompileSnapshot(ws)
	if err != nil {
		t.Fatalf("CompileSnapshot: %v", err)
	}
	var projCount int
	for _, n := range snap.Nodes {
		if n.Kind == choreo.KindProjection && n.Name == "ExpenseBoard" {
			projCount++
		}
	}
	if projCount != 1 {
		t.Fatalf("expected exactly 1 ExpenseBoard projection node, got %d (%+v)", projCount, snap.Nodes)
	}

	// Also verify deduplication when a scenario targets the published contract (selectReactions active)
	// and when the reaction only declares projects.
	srcOnlyProj := strings.Replace(src, "    publishes treasury.integration.expense_submitted.v1 via \"ExpenseSubmitted Outbound ACL\"\n", "", 1)
	f2, diags2 := spec.ParseFile("treasury2.choreo", []byte(srcOnlyProj))
	if len(diags2) > 0 {
		t.Fatalf("unexpected parse diags2: %+v", diags2)
	}
	snap2, err := spec.CompileSnapshot(spec.MergeFiles("", f2))
	if err != nil {
		t.Fatalf("CompileSnapshot2: %v", err)
	}
	projCount = 0
	for _, n := range snap2.Nodes {
		if n.Kind == choreo.KindProjection && n.Name == "ExpenseBoard" {
			projCount++
		}
	}
	if projCount != 1 {
		t.Fatalf("expected exactly 1 ExpenseBoard projection node without publishes, got %d (%+v)", projCount, snap2.Nodes)
	}

	// Two separate reactions projecting the same read model without a projection { on ... } block still emit once.
	srcTwoReactions := `context treasury {
  projection ExpenseBoard
  event ExpenseSubmitted v1
  command SubmitExpense { emits ExpenseSubmitted }
  actor Clerk { dispatches SubmitExpense }
  on ExpenseSubmitted { projects ExpenseBoard }
  on ExpenseSubmitted { projects ExpenseBoard }
}
scenario "s" {
  flow treasury.SubmitExpense by Clerk -> succeeded { reaches treasury.ExpenseSubmitted }
}
`
	f3, diags3 := spec.ParseFile("treasury3.choreo", []byte(srcTwoReactions))
	if len(diags3) > 0 {
		t.Fatalf("unexpected parse diags3: %+v", diags3)
	}
	snap3, err := spec.CompileSnapshot(spec.MergeFiles("", f3))
	if err != nil {
		t.Fatalf("CompileSnapshot3: %v", err)
	}
	projCount = 0
	for _, n := range snap3.Nodes {
		if n.Kind == choreo.KindProjection && n.Name == "ExpenseBoard" {
			projCount++
		}
	}
	if projCount != 1 {
		t.Fatalf("expected exactly 1 ExpenseBoard projection node across duplicate reactions, got %d (%+v)", projCount, snap3.Nodes)
	}
}
