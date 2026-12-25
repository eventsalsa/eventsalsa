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
	fmt.Fprintf(&sb, "scenario \"deep\" {\n  flow chain.C0 by Starter -> succeeded {\n    reaches chain.E%d\n  }\n}\n", steps-1)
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
  flow loop.StartCycle by Clerk -> succeeded {
    reaches loop.CycleEvent
  }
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
			name: "undeclared context in scenario flow",
			src: `
context orders {
  event OrderPlaced v1
  command PlaceOrder { emits OrderPlaced }
}
scenario "bad-ctx" {
  flow ghost.PlaceOrder -> succeeded
}
`,
			wantErr: "undeclared context \"ghost\"",
		},
		{
			name: "undeclared command in scenario flow",
			src: `
context orders {
  event OrderPlaced v1
  command PlaceOrder { emits OrderPlaced }
}
scenario "bad-cmd" {
  flow orders.MissingCmd -> succeeded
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
  flow orders.PlaceOrder by Customer -> succeeded {
    reaches orders.OrderPlaced
  }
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
  flow orders.PlaceOrder by Customer -> succeeded {
    reaches orders.OrderPlaced
  }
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
  flow orders.PlaceOrder from GhostExt -> succeeded {
    reaches orders.OrderPlaced
  }
}
`,
			wantErr: "undeclared external \"GhostExt\" for command orders.PlaceOrder",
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
  flow orders.PlaceOrder from Adyen -> succeeded {
    reaches orders.OrderPlaced
  }
}
`,
			wantErr: "undeclared external \"Adyen\" for command orders.PlaceOrder",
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
  flow orders.PlaceOrder by Customer -> succeeded {
    reaches orders.OrderPlaced
  }
}
`,
			wantErr: "undeclared projection orders.GhostView",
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

func TestCompileSnapshot_FailsOnUnreachableTargets(t *testing.T) {
	t.Parallel()

	base := `
context payments {
  external Stripe
  event PaymentCaptured v1
  event PaymentDeclined v1
  event PaymentRefunded v1
  contract payments.integration.captured.v1
  contract payments.integration.refunded.v1

  command PayOrder {
    emits PaymentCaptured, PaymentDeclined
  }
  actor Buyer {
    dispatches PayOrder
  }
  on PaymentCaptured {
    publishes payments.integration.captured.v1 via "Captured ACL"
  }
}
`
	cases := []struct {
		name    string
		flow    string
		wantErr string
	}{
		{
			name: "unreachable reaches event",
			flow: `
scenario "bad-reaches" {
  flow payments.PayOrder by Buyer -> succeeded {
    reaches payments.PaymentRefunded
  }
}
`,
			wantErr: "unreachable target event:payments.PaymentRefunded from command payments.PayOrder",
		},
		{
			name: "unreachable publishes contract",
			flow: `
scenario "bad-publishes" {
  flow payments.PayOrder by Buyer -> succeeded {
    reaches payments.PaymentCaptured
    publishes payments.integration.refunded.v1
  }
}
`,
			wantErr: "unreachable target contract:payments.integration.refunded.v1 from command payments.PayOrder",
		},
		{
			name: "unreachable calls external",
			flow: `
scenario "bad-calls" {
  flow payments.PayOrder by Buyer -> succeeded {
    reaches payments.PaymentCaptured
    calls Stripe
  }
}
`,
			wantErr: "unreachable target external:Stripe from command payments.PayOrder",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ws := loadWorkspaceFromSource(t, "unreachable.choreo", base+tc.flow)
			_, err := spec.CompileSnapshot(ws)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("CompileSnapshot err = %v, want substring %q", err, tc.wantErr)
			}
		})
	}
}

func TestCompileSnapshot_ZeroMatchGuardsKeepOnlyUnguardedRules(t *testing.T) {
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

scenario "stop-at-submitted" {
  flow orders.SubmitOrder by Customer -> succeeded {
    reaches orders.OrderSubmitted
  }
}
`
	ws := loadWorkspaceFromSource(t, "guards.choreo", src)
	snap, err := spec.CompileSnapshot(ws)
	if err != nil {
		t.Fatalf("CompileSnapshot: %v", err)
	}

	nodes := make(map[string]bool)
	for _, n := range snap.Nodes {
		if n.FlowKey == "stop-at-submitted" {
			nodes[n.Name] = true
		}
	}
	for _, want := range []string{"OrderSubmitted", "AuditPolicy", "AuditRecorded", "AlwaysBill", "InvoiceQueued"} {
		if !nodes[want] {
			t.Fatalf("expected unguarded node %q to be preserved, got %+v", want, nodes)
		}
	}
	for _, drop := range []string{"HighValuePolicy", "HighValueFlagged", "FraudPolicy", "FraudFlagged", "ConditionalReview", "ReviewQueued", "ConditionalEscalation", "EscalationQueued"} {
		if nodes[drop] {
			t.Fatalf("expected unmatched guarded node %q to be omitted, got %+v", drop, nodes)
		}
	}
}

func TestCompileSnapshot_MultiEventCommandValidVsUnreachableAndDownstreamZeroMatch(t *testing.T) {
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

scenario "captured-only" {
  flow payments.PayOrder by Buyer -> succeeded {
    reaches payments.PaymentCaptured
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
		if n.FlowKey == "captured-only" {
			nodes[n.Name] = true
		}
	}
	if !nodes["PaymentCaptured"] || nodes["PaymentDeclined"] {
		t.Fatalf("expected only PaymentCaptured to be emitted, got %+v", nodes)
	}
	if nodes["FollowUpSucceeded"] || nodes["FollowUpFailed"] {
		t.Fatalf("downstream multi-event command with zero matching targets must not emit contradictory siblings: %+v", nodes)
	}

	unreachableSrc := src + `
scenario "missing-event" {
  flow payments.PayOrder by Buyer -> succeeded {
    reaches payments.PaymentRefunded
  }
}
`
	unreachableWS := loadWorkspaceFromSource(t, "multi_event_bad.choreo", unreachableSrc)
	_, err = spec.CompileSnapshot(unreachableWS)
	if err == nil || !strings.Contains(err.Error(), "unreachable target event:payments.PaymentRefunded from command payments.PayOrder") {
		t.Fatalf("expected unreachable target error for multi-event command, got %v", err)
	}
}
