package spec_test

import (
	"fmt"
	"strings"
	"testing"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/choreo/spec"
)

func buildDeepChainSpec(steps int) string {
	var sb strings.Builder
	sb.WriteString("context chain {\n")
	for i := range steps {
		fmt.Fprintf(&sb, "  event E%d v1\n", i)
		fmt.Fprintf(&sb, "  command C%d { emits E%d }\n", i, i)
	}
	sb.WriteString("  actor Starter { dispatches C0 }\n")
	for i := range steps - 1 {
		fmt.Fprintf(&sb, "  policy P%d {\n    on E%d { dispatches C%d }\n  }\n", i, i, i+1)
	}
	sb.WriteString("}\n")
	sb.WriteString("scenario \"deep\" {\n  step chain.C0 by Starter\n}\n")
	return sb.String()
}

func TestCompileSnapshot_CycleDetectedRegardlessOfMaxCausalDepth(t *testing.T) {
	t.Parallel()

	src := `
context loop {
  event CycleEvent v1
  command StartCycle { emits CycleEvent }
  actor Clerk { dispatches StartCycle }
  command CycleCmd { emits CycleEvent }
  policy CyclePolicy {
    on CycleEvent { dispatches CycleCmd }
  }
}
scenario "cycle" {
  step loop.StartCycle by Clerk
}
`
	ws := loadWorkspaceFromSource(t, "cycle_max_depth.choreo", src)
	_, err := spec.CompileSnapshot(ws, choreo.WithMaxCausalDepth(200))
	if err == nil || !strings.Contains(err.Error(), "causal cycle detected") {
		t.Fatalf("expected causal cycle error with WithMaxCausalDepth(200), got %v", err)
	}
}

func TestCompileSnapshot_HonorsCustomMaxCausalDepthOnAcyclicGraph(t *testing.T) {
	t.Parallel()

	// 25 steps emit 25 commands + 25 events + 24 policies = 74 nodes (depth 73 > DefaultMaxCausalDepth 64).
	ws := loadWorkspaceFromSource(t, "deep_chain.choreo", buildDeepChainSpec(25))

	_, err := spec.CompileSnapshot(ws)
	if err == nil || !strings.Contains(err.Error(), "causal depth exceeds 64") {
		t.Fatalf("expected default depth overflow at 64, got %v", err)
	}

	if _, err := spec.CompileSnapshot(ws, choreo.WithMaxCausalDepth(200)); err != nil {
		t.Fatalf("expected WithMaxCausalDepth(200) to allow acyclic depth 73, got %v", err)
	}

	_, err = spec.CompileSnapshot(ws, choreo.WithMaxCausalDepth(10))
	if err == nil || !strings.Contains(err.Error(), "causal depth exceeds 10") {
		t.Fatalf("expected WithMaxCausalDepth(10) overflow, got %v", err)
	}
}

func TestCompileSnapshot_FailsOnMissingSymbols(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		src     string
		wantErr string
	}{
		{
			name: "undeclared context in scenario step",
			src: `
context orders {
  event OrderPlaced v1
  command PlaceOrder { emits OrderPlaced }
  actor Customer { dispatches PlaceOrder }
}
scenario "bad-ctx" {
  step ghost.PlaceOrder by Customer
}
`,
			wantErr: "undeclared context \"ghost\"",
		},
		{
			name: "undeclared command in scenario step",
			src: `
context orders {
  event OrderPlaced v1
  command PlaceOrder { emits OrderPlaced }
  actor Customer { dispatches PlaceOrder }
}
scenario "bad-cmd" {
  step orders.MissingCmd by Customer
}
`,
			wantErr: "undeclared command orders.MissingCmd",
		},
		{
			name: "undeclared command in policy dispatch",
			src: `
context orders {
  event OrderPlaced v1
  command PlaceOrder { emits OrderPlaced }
  actor Customer { dispatches PlaceOrder }
  policy BadPolicy {
    on OrderPlaced { dispatches MissingCmd }
  }
}
scenario "bad-policy-cmd" {
  step orders.PlaceOrder by Customer
}
`,
			wantErr: "undeclared command orders.MissingCmd",
		},
		{
			name: "undeclared policy in reaction trigger",
			src: `
context orders {
  event OrderPlaced v1
  command PlaceOrder { emits OrderPlaced }
  actor Customer { dispatches PlaceOrder }
  on OrderPlaced {
    triggers GhostPolicy
  }
}
scenario "bad-trigger" {
  step orders.PlaceOrder by Customer
}
`,
			wantErr: "undeclared policy orders.GhostPolicy",
		},
		{
			name: "undeclared external when command has no externals",
			src: `
context orders {
  event OrderPlaced v1
  command PlaceOrder { emits OrderPlaced }
}
scenario "bad-ext-empty" {
  step orders.PlaceOrder from GhostExt
}
`,
			wantErr: `external "GhostExt" does not dispatch orders.PlaceOrder`,
		},
		{
			name: "undeclared external when command has other externals",
			src: `
context orders {
  event OrderPlaced v1
  command PlaceOrder { emits OrderPlaced }
  external Stripe { dispatches PlaceOrder via "Stripe ACL" }
}
scenario "bad-ext-mismatch" {
  step orders.PlaceOrder from Adyen
}
`,
			wantErr: `external "Adyen" does not dispatch orders.PlaceOrder`,
		},
		{
			name: "undeclared projection in reaction",
			src: `
context orders {
  event OrderPlaced v1
  command PlaceOrder { emits OrderPlaced }
  actor Customer { dispatches PlaceOrder }
  on OrderPlaced {
    projects GhostView
  }
}
scenario "bad-proj" {
  step orders.PlaceOrder by Customer
}
`,
			wantErr: "undeclared projection orders.GhostView",
		},
		{
			name: "undeclared contract in publish rule",
			src: `
context orders {
  event OrderPlaced v1
  command PlaceOrder { emits OrderPlaced }
  actor Customer { dispatches PlaceOrder }
  on OrderPlaced {
    publishes orders.integration.undeclared.v1 via "Orders ACL"
  }
}
scenario "bad-contract" {
  step orders.PlaceOrder by Customer
}
`,
			wantErr: `undeclared contract "orders.integration.undeclared.v1"`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ws := loadWorkspaceFromSource(t, "missing.choreo", tc.src)
			_, err := spec.CompileSnapshot(ws)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("CompileSnapshot err = %v, want substring %q", err, tc.wantErr)
			}
		})
	}
}

func TestCompileSnapshot_GuardedRulesRequireExplicitWhenActivation(t *testing.T) {
	t.Parallel()

	src := `
context orders {
  event OrderSubmitted v1
  event AuditRecorded v1
  event HighValueFlagged v1
  event FraudFlagged v1
  contract orders.integration.submitted.v1

  command SubmitOrder { emits OrderSubmitted }
  actor Customer { dispatches SubmitOrder }
  command RecordAudit { emits AuditRecorded }
  command FlagHighValue { emits HighValueFlagged }
  command FlagFraud { emits FraudFlagged }

  on OrderSubmitted {
    publishes orders.integration.submitted.v1 via "Submitted ACL"
  }
  policy AuditPolicy {
    on OrderSubmitted { dispatches RecordAudit }
  }
  policy HighValuePolicy {
    on OrderSubmitted when "total > 1000" { dispatches FlagHighValue }
  }
  policy FraudPolicy {
    on OrderSubmitted when "risk score high" { dispatches FlagFraud }
  }
}

context billing {
  event InvoiceQueued v1
  event ReviewQueued v1
  event EscalationQueued v1
  command QueueInvoice { emits InvoiceQueued }
  command QueueReview { emits ReviewQueued }
  command QueueEscalation { emits EscalationQueued }

  policy AlwaysBill {
    on contract orders.integration.submitted.v1 via "Bill ACL" { dispatches QueueInvoice }
  }
  policy ConditionalReview {
    on contract orders.integration.submitted.v1 via "Review ACL" when "manual review" { dispatches QueueReview }
  }
  policy ConditionalEscalation {
    on contract orders.integration.submitted.v1 via "Escalation ACL" when "VIP account" { dispatches QueueEscalation }
  }
}

scenario "unguarded-only" {
  step orders.SubmitOrder by Customer
}

scenario "with-guards" {
  step orders.SubmitOrder by Customer {
    orders.HighValuePolicy when "total > 1000"
    billing.ConditionalReview when "manual review"
  }
}
`
	ws := loadWorkspaceFromSource(t, "guards.choreo", src)
	snap, err := spec.CompileSnapshot(ws)
	if err != nil {
		t.Fatalf("CompileSnapshot: %v", err)
	}

	nodesFor := func(fk string) map[string]bool {
		out := make(map[string]bool)
		for _, n := range snap.Nodes {
			if n.FlowKey == fk {
				out[n.Name] = true
			}
		}
		return out
	}

	un := nodesFor("unguarded-only")
	for _, want := range []string{"OrderSubmitted", "AuditPolicy", "AuditRecorded", "AlwaysBill", "InvoiceQueued"} {
		if !un[want] {
			t.Fatalf("expected unguarded node %q, got %+v", want, un)
		}
	}
	for _, drop := range []string{"HighValuePolicy", "HighValueFlagged", "FraudPolicy", "FraudFlagged", "ConditionalReview", "ReviewQueued", "ConditionalEscalation", "EscalationQueued"} {
		if un[drop] {
			t.Fatalf("expected unrequested guarded node %q to be omitted, got %+v", drop, un)
		}
	}

	wg := nodesFor("with-guards")
	for _, want := range []string{"AuditPolicy", "AlwaysBill", "HighValuePolicy", "HighValueFlagged", "ConditionalReview", "ReviewQueued"} {
		if !wg[want] {
			t.Fatalf("expected activated guarded node %q, got %+v", want, wg)
		}
	}
	for _, drop := range []string{"FraudPolicy", "FraudFlagged", "ConditionalEscalation", "EscalationQueued"} {
		if wg[drop] {
			t.Fatalf("expected unrequested guarded node %q to be omitted, got %+v", drop, wg)
		}
	}
}

func TestCompileSnapshot_MultiEventCommandRequiresExplicitSelection(t *testing.T) {
	t.Parallel()

	src := `
context payments {
  event PaymentCaptured v1
  event PaymentDeclined v1
  event ReceiptSent v1
  event FollowUpFailed v1
  event FollowUpSucceeded v1

  command PayOrder {
    emits PaymentCaptured, PaymentDeclined
  }
  actor Buyer { dispatches PayOrder }
  command SendReceipt { emits ReceiptSent }
  command Reconcile { emits FollowUpSucceeded, FollowUpFailed }

  policy ReceiptPolicy {
    on PaymentCaptured { dispatches SendReceipt }
  }
  policy ReconcilePolicy {
    on PaymentCaptured { dispatches Reconcile }
  }
}

scenario "captured-explicit" {
  step payments.PayOrder by Buyer -> PaymentCaptured {
    payments.Reconcile -> FollowUpSucceeded
  }
}
`
	ws := loadWorkspaceFromSource(t, "multi_event.choreo", src)
	snap, err := spec.CompileSnapshot(ws)
	if err != nil {
		t.Fatalf("CompileSnapshot: %v", err)
	}
	nodes := make(map[string]bool)
	for _, n := range snap.Nodes {
		if n.FlowKey == "captured-explicit" {
			nodes[n.Name] = true
		}
	}
	if !nodes["PaymentCaptured"] || nodes["PaymentDeclined"] || !nodes["FollowUpSucceeded"] || nodes["FollowUpFailed"] {
		t.Fatalf("unexpected multi-event expansion: %+v", nodes)
	}

	t.Run("omitted entry multi-emit fails", func(t *testing.T) {
		t.Parallel()
		bad := strings.Replace(src, "step payments.PayOrder by Buyer -> PaymentCaptured {", "step payments.PayOrder by Buyer {", 1)
		badWS := loadWorkspaceFromSource(t, "bad_entry_multi.choreo", bad)
		_, err := spec.CompileSnapshot(badWS)
		if err == nil || !strings.Contains(err.Error(), "emits 2 events") {
			t.Fatalf("expected multi-emit error, got %v", err)
		}
	})

	t.Run("omitted downstream multi-emit fails", func(t *testing.T) {
		t.Parallel()
		bad := strings.Replace(src, "payments.Reconcile -> FollowUpSucceeded", "", 1)
		bad = strings.Replace(bad, "{\n    \n  }", "", 1)
		badWS := loadWorkspaceFromSource(t, "bad_down_multi.choreo", bad)
		_, err := spec.CompileSnapshot(badWS)
		if err == nil || !strings.Contains(err.Error(), "downstream command payments.Reconcile emits 2 events") {
			t.Fatalf("expected downstream multi-emit error, got %v", err)
		}
	})

	t.Run("invalid event on multi-emit command fails", func(t *testing.T) {
		t.Parallel()
		bad := strings.Replace(src, "-> PaymentCaptured", "-> PaymentRefunded", 1)
		badWS := loadWorkspaceFromSource(t, "bad_emit_event.choreo", bad)
		_, err := spec.CompileSnapshot(badWS)
		if err == nil || !strings.Contains(err.Error(), "does not emit \"PaymentRefunded\"") {
			t.Fatalf("expected does-not-emit error, got %v", err)
		}
	})
}

func TestParseProjectionOnBlock_RejectsProjects(t *testing.T) {
	t.Parallel()

	src := `context orders {
  event OrderPlaced v1
  projection OrderSummary {
    on OrderPlaced {
      projects OtherView, AnotherView
    }
  }
}
`
	_, diags := spec.ParseFile("proj.choreo", []byte(src))
	if len(diags) != 1 {
		t.Fatalf("expected exactly 1 parse diagnostic without cascading errors, got %d: %+v", len(diags), diags)
	}
	if diags[0].Code != "CHOREO001" || !strings.Contains(diags[0].Message, "projects") {
		t.Fatalf("unexpected diagnostic: %+v", diags[0])
	}

	if _, err := spec.FormatSource("proj.choreo", []byte(src)); err == nil || !strings.Contains(err.Error(), "CHOREO001") {
		t.Fatalf("expected FormatSource to refuse formatting invalid projection on block, got %v", err)
	}
}
