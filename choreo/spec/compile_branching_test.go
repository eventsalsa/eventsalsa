package spec_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/choreo/spec"
)

func TestCompileSnapshot_ExplicitGuardActivationAndUnusedRuleErrors(t *testing.T) {
	t.Parallel()

	src := `
context loans {
  actor Clerk
  external AuditAPI
  external EmailAPI

  event LoanReturned v1
  event CopyRestocked v1
  event CopyQuarantined v1
  contract loans.integration.loan_returned.v1

  command ReturnLoan {
    emits LoanReturned
  }
  actor Clerk {
    dispatches ReturnLoan
  }
  command RestockCopy {
    emits CopyRestocked
  }
  command QuarantineCopy {
    emits CopyQuarantined
  }

  on LoanReturned {
    publishes loans.integration.loan_returned.v1 via "LoanReturned Outbound ACL"
  }

  policy RestockPolicy {
    on LoanReturned when "copy is intact" {
      dispatches RestockCopy
    }
  }
  policy DamagePolicy {
    on LoanReturned when "copy is damaged" {
      dispatches QuarantineCopy
    }
  }
  policy NotifyPolicy {
    on LoanReturned when "notification requested" {
      calls AuditAPI via "Audit ACL"
      calls EmailAPI via "Email ACL"
    }
  }
}

context archive {
  event ReturnArchived v1
  command ArchiveReturn { emits ReturnArchived }
  policy ArchivePolicy {
    on contract loans.integration.loan_returned.v1 via "Archive Inbound ACL" when "archiving enabled" {
      dispatches ArchiveReturn
    }
  }
}

context billing {
  event FeeAssessed v1
  command AssessFee { emits FeeAssessed }
  policy BillingPolicy {
    on contract loans.integration.loan_returned.v1 via "Billing Inbound ACL" when "fee applicable" {
      dispatches AssessFee
    }
  }
}

scenario "return-good" {
  step loans.ReturnLoan by Clerk {
    loans.RestockPolicy when "copy is intact"
  }
}

scenario "return-archived" {
  step loans.ReturnLoan by Clerk {
    archive.ArchivePolicy when "archiving enabled"
  }
}

scenario "return-audit-only" {
  step loans.ReturnLoan by Clerk {
    loans.NotifyPolicy when "notification requested"
  }
}

scenario "return-fallback" {
  step loans.ReturnLoan by Clerk
}
`

	dir := t.TempDir()
	path := filepath.Join(dir, "branching.choreo")
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatalf("write spec: %v", err)
	}
	ws, diags, err := spec.LoadPath(dir)
	if err != nil || len(diags) > 0 {
		t.Fatalf("LoadPath: err=%v diags=%+v", err, diags)
	}
	snap, err := spec.CompileSnapshot(ws)
	if err != nil {
		t.Fatalf("CompileSnapshot: %v", err)
	}

	flowNodes := func(flowKey string) map[string]bool {
		out := make(map[string]bool)
		for _, n := range snap.Nodes {
			if n.FlowKey == flowKey {
				out[n.Name] = true
			}
		}
		return out
	}

	good := flowNodes("return-good")
	if !good["RestockPolicy"] || !good["CopyRestocked"] {
		t.Fatalf("return-good missing restock branch: %+v", good)
	}
	if good["DamagePolicy"] || good["CopyQuarantined"] || good["NotifyPolicy"] || good["AuditAPI"] || good["EmailAPI"] {
		t.Fatalf("return-good leaked unrequested guarded policy branches: %+v", good)
	}
	if !good["LoanReturned Outbound ACL"] {
		t.Fatalf("return-good should retain unguarded reaction publish: %+v", good)
	}

	archived := flowNodes("return-archived")
	if !archived["ArchivePolicy"] || !archived["ReturnArchived"] {
		t.Fatalf("return-archived missing archive subscriber: %+v", archived)
	}
	if archived["BillingPolicy"] || archived["FeeAssessed"] {
		t.Fatalf("return-archived leaked unrequested subscriber: %+v", archived)
	}

	audit := flowNodes("return-audit-only")
	if !audit["AuditAPI"] || !audit["EmailAPI"] || audit["DamagePolicy"] || audit["RestockPolicy"] {
		t.Fatalf("return-audit-only should keep activated guard atomically and omit unrequested guards: %+v", audit)
	}

	fallback := flowNodes("return-fallback")
	if !fallback["LoanReturned"] || !fallback["LoanReturned Outbound ACL"] {
		t.Fatalf("return-fallback should retain unguarded nodes: %+v", fallback)
	}
	if fallback["RestockPolicy"] || fallback["DamagePolicy"] || fallback["NotifyPolicy"] {
		t.Fatalf("return-fallback must not expand unrequested guarded policies: %+v", fallback)
	}
}

func TestCompileSnapshot_CycleTerminatesWithDepthError(t *testing.T) {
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
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "cycle.choreo"), []byte(src), 0o600); err != nil {
		t.Fatalf("write spec: %v", err)
	}
	ws, diags, err := spec.LoadPath(dir)
	if err != nil || len(diags) > 0 {
		t.Fatalf("LoadPath: err=%v diags=%+v", err, diags)
	}
	_, err = spec.CompileSnapshot(ws)
	if err == nil || !strings.Contains(err.Error(), "causal cycle detected") {
		t.Fatalf("expected causal cycle error on cyclic spec, got %v", err)
	}
}

func TestCompilePreviewSnapshot_SynthesizesOneFlowPerUncoveredInitiator(t *testing.T) {
	t.Parallel()

	t.Run("actor covered synthesizes external", func(t *testing.T) {
		t.Parallel()
		src := `
context orders {
  event OrderCanceled v1
  command CancelOrder { emits OrderCanceled }
  actor Customer { dispatches CancelOrder }
  external Stripe { dispatches CancelOrder via "Stripe Cancel ACL" }
}
scenario "customer-cancel" {
  step orders.CancelOrder by Customer
}
`
		ws := loadWorkspaceFromSource(t, "dual_actor_covered.choreo", src)

		strictSnap, err := spec.CompileSnapshot(ws)
		if err != nil {
			t.Fatalf("CompileSnapshot: %v", err)
		}
		for _, f := range strictSnap.Flows {
			if f.FlowKey == "" || f.Synthesized {
				t.Fatalf("CompileSnapshot must not synthesize uncovered flows, got %+v", strictSnap.Flows)
			}
		}

		snap, err := spec.CompilePreviewSnapshot(ws)
		if err != nil {
			t.Fatalf("CompilePreviewSnapshot: %v", err)
		}
		var sawCustomerFlow, sawSynthStripe bool
		for _, n := range snap.Nodes {
			if n.FlowKey == "customer-cancel" && n.Synthesized {
				t.Fatalf("declared scenario node must not be synthesized: %+v", n)
			}
			if n.FlowKey == "" && !n.Synthesized {
				t.Fatalf("uncovered node must be marked synthesized: %+v", n)
			}
			if n.Kind == choreo.KindCommand && n.Name == "CancelOrder" {
				if n.FlowKey == "customer-cancel" && n.Actor == "Customer" {
					sawCustomerFlow = true
				}
				if n.FlowKey == "" && n.External == "Stripe" && n.Synthesized {
					sawSynthStripe = true
				}
			}
		}
		if !sawCustomerFlow || !sawSynthStripe {
			t.Fatalf("expected declared Customer flow and synthesized Stripe flow (customer=%t stripe=%t)", sawCustomerFlow, sawSynthStripe)
		}
		rep, err := spec.Verify(ws, snap, spec.VerifyConfig{})
		if err != nil {
			t.Fatalf("Verify(previewSnap): %v", err)
		}
		if rep.OK || len(rep.Mismatches) != 1 || rep.Mismatches[0].Kind != "undeclared-flow" {
			t.Fatalf("expected preview snapshot with synthesized blank flowKey to report undeclared-flow, got %+v", rep.Mismatches)
		}
	})

	t.Run("multiple uncovered actors and externals each get distinct synthesized flow", func(t *testing.T) {
		t.Parallel()
		src := `
context orders {
  event OrderCanceled v1
  command CancelOrder { emits OrderCanceled }
  actor Customer { dispatches CancelOrder }
  actor SupportAgent { dispatches CancelOrder }
  external Stripe { dispatches CancelOrder via "Stripe Cancel ACL" }
  external Adyen { dispatches CancelOrder via "Adyen Cancel ACL" }
}
`
		ws := loadWorkspaceFromSource(t, "all_uncovered.choreo", src)
		snap, err := spec.CompilePreviewSnapshot(ws)
		if err != nil {
			t.Fatalf("CompilePreviewSnapshot: %v", err)
		}
		if len(snap.Flows) != 4 {
			t.Fatalf("expected 4 distinct synthesized flows (2 actors + 2 externals), got %d: %+v", len(snap.Flows), snap.Flows)
		}
		seen := make(map[string]bool)
		for _, f := range snap.Flows {
			if !f.Synthesized || f.FlowKey != "" {
				t.Fatalf("expected synthesized blank-flowKey flow, got %+v", f)
			}
			switch {
			case f.Actor != "":
				seen["actor:"+f.Actor] = true
			case f.External != "":
				seen["ext:"+f.External] = true
			default:
				t.Fatalf("synthesized flow missing single initiator (collapsed!): %+v", f)
			}
		}
		for _, want := range []string{"actor:Customer", "actor:SupportAgent", "ext:Stripe", "ext:Adyen"} {
			if !seen[want] {
				t.Fatalf("missing distinct synthesized flow %q in %v", want, seen)
			}
		}
	})

	t.Run("same name actor and external remain distinct", func(t *testing.T) {
		t.Parallel()
		src := `
context orders {
  event OrderCanceled v1
  command CancelOrder { emits OrderCanceled }
  actor Stripe { dispatches CancelOrder }
  external Stripe { dispatches CancelOrder via "Stripe Webhook ACL" }
}
scenario "actor-stripe" {
  step orders.CancelOrder by Stripe
}
`
		ws := loadWorkspaceFromSource(t, "same_name.choreo", src)
		snap, err := spec.CompilePreviewSnapshot(ws)
		if err != nil {
			t.Fatalf("CompilePreviewSnapshot: %v", err)
		}
		var sawSynthExternal bool
		for _, n := range snap.Nodes {
			if n.Kind == choreo.KindCommand && n.Name == "CancelOrder" && n.FlowKey == "" && n.External == "Stripe" && n.Synthesized {
				sawSynthExternal = true
			}
		}
		if !sawSynthExternal {
			t.Fatalf("expected synthesized external Stripe entry distinct from actor Stripe, nodes=%+v", snap.Nodes)
		}
	})

	t.Run("rejected actor scenario keeps actor covered and synthesizes external", func(t *testing.T) {
		t.Parallel()
		src := `
context orders {
  event OrderCanceled v1
  command CancelOrder { emits OrderCanceled }
  actor Customer { dispatches CancelOrder }
  external Stripe { dispatches CancelOrder via "Stripe Cancel ACL" }
}
scenario "customer-rejected" {
  step orders.CancelOrder by Customer -> rejected
}
`
		ws := loadWorkspaceFromSource(t, "rejected_actor.choreo", src)
		snap, err := spec.CompilePreviewSnapshot(ws)
		if err != nil {
			t.Fatalf("CompilePreviewSnapshot: %v", err)
		}
		var synthActors, synthExts []string
		for _, n := range snap.Nodes {
			if n.Kind == choreo.KindCommand && n.Name == "CancelOrder" && n.FlowKey == "" && n.Synthesized {
				if n.Actor != "" {
					synthActors = append(synthActors, n.Actor)
				}
				if n.External != "" {
					synthExts = append(synthExts, n.External)
				}
			}
		}
		if len(synthActors) != 0 || len(synthExts) != 1 || synthExts[0] != "Stripe" {
			t.Fatalf("expected no synthesized actor and synthesized Stripe only, got actors=%v exts=%v", synthActors, synthExts)
		}
	})
}

func TestCompilePreviewSnapshot_StampsSynthesizedOnAllNodeKinds(t *testing.T) {
	t.Parallel()

	src := `
context orders {
  contract orders.integration.order_canceled.v1
  projection order_summary {
    on OrderCanceled
  }
  event OrderCanceled v1
  command CancelOrder {
    emits OrderCanceled
  }
  actor Customer {
    dispatches CancelOrder
  }
  external Stripe {
    dispatches CancelOrder via "Stripe Cancel ACL"
  }
  on OrderCanceled {
    publishes orders.integration.order_canceled.v1 via "OrderCanceled Outbound ACL"
  }
}

context billing {
  event RefundIssued v1
  command IssueRefund {
    emits RefundIssued
  }
  external SendGrid {}
  policy RefundPolicy {
    on contract orders.integration.order_canceled.v1 via "OrderCanceled Inbound ACL" {
      calls SendGrid via "SendGrid Email ACL"
      dispatches IssueRefund
    }
  }
}

scenario "customer-rejected" {
  step orders.CancelOrder by Customer -> rejected
}
`
	ws := loadWorkspaceFromSource(t, "all_kinds_synth.choreo", src)
	snap, err := spec.CompilePreviewSnapshot(ws)
	if err != nil {
		t.Fatalf("CompilePreviewSnapshot: %v", err)
	}

	var synthTraceID, declaredTraceID string
	for _, f := range snap.Flows {
		switch f.FlowKey {
		case "customer-rejected":
			if f.Synthesized {
				t.Fatalf("declared flow must not be synthesized: %+v", f)
			}
			declaredTraceID = f.TraceID
		case "":
			if !f.Synthesized {
				t.Fatalf("synthesized flow must have Synthesized=true: %+v", f)
			}
			synthTraceID = f.TraceID
		default:
			t.Fatalf("unexpected flow: %+v", f)
		}
	}
	if declaredTraceID == "" || synthTraceID == "" {
		t.Fatalf("expected both declared and synthesized flows, got %+v", snap.Flows)
	}

	seenKinds := make(map[string]bool)
	for _, n := range snap.Nodes {
		if n.TraceID == declaredTraceID {
			if n.Synthesized {
				t.Fatalf("declared node must have Synthesized=false: %+v", n)
			}
			continue
		}
		if n.TraceID != synthTraceID || !n.Synthesized {
			t.Fatalf("unexpected or non-synthesized preview node: %+v", n)
		}
		key := string(n.Kind)
		if n.BoundaryRole != "" {
			key += ":" + string(n.BoundaryRole)
		}
		seenKinds[key] = true
	}

	for _, want := range []string{
		"external",
		"boundary:inbound-acl",
		"command",
		"event",
		"projection",
		"boundary:outbound-acl",
		"boundary:integration-event",
		"policy",
	} {
		if !seenKinds[want] {
			t.Fatalf("expected synthesized node kind %q, got %v", want, seenKinds)
		}
	}
}
