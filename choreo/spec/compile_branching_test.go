package spec_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/choreo/spec"
)

func TestCompileSnapshot_PrunesUnselectedConditionalBranches(t *testing.T) {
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
  flow loans.ReturnLoan by Clerk -> succeeded {
    reaches loans.LoanReturned, loans.CopyRestocked
  }
}

scenario "return-archived" {
  flow loans.ReturnLoan by Clerk -> succeeded {
    reaches loans.LoanReturned, archive.ReturnArchived
    publishes loans.integration.loan_returned.v1
  }
}

scenario "return-audit-only" {
  flow loans.ReturnLoan by Clerk -> succeeded {
    reaches loans.LoanReturned
    calls AuditAPI
  }
}

scenario "return-fallback" {
  flow loans.ReturnLoan by Clerk -> succeeded {
    reaches loans.LoanReturned
  }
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
	// Policy siblings on LoanReturned are pruned when another sibling policy matches;
	// the single unconditional `on LoanReturned { publishes ... }` reaction is kept
	// independently (matching real flows where outbound publishes run alongside policies).
	if good["DamagePolicy"] || good["CopyQuarantined"] || good["NotifyPolicy"] || good["AuditAPI"] || good["EmailAPI"] {
		t.Fatalf("return-good leaked unselected sibling policy branches: %+v", good)
	}
	if !good["LoanReturned Outbound ACL"] {
		t.Fatalf("return-good should retain independent single reaction publish: %+v", good)
	}

	archived := flowNodes("return-archived")
	if !archived["ArchivePolicy"] || !archived["ReturnArchived"] {
		t.Fatalf("return-archived missing archive subscriber: %+v", archived)
	}
	if archived["BillingPolicy"] || archived["FeeAssessed"] {
		t.Fatalf("return-archived leaked unselected subscriber: %+v", archived)
	}

	audit := flowNodes("return-audit-only")
	if !audit["AuditAPI"] || !audit["EmailAPI"] || audit["DamagePolicy"] || audit["RestockPolicy"] {
		t.Fatalf("return-audit-only should keep matched guarded rule atomically and prune sibling guards: %+v", audit)
	}

	fallback := flowNodes("return-fallback")
	if !fallback["LoanReturned"] || !fallback["LoanReturned Outbound ACL"] {
		t.Fatalf("return-fallback should retain unguarded nodes: %+v", fallback)
	}
	if fallback["RestockPolicy"] || fallback["DamagePolicy"] || fallback["NotifyPolicy"] {
		t.Fatalf("return-fallback must not dump unmatched guarded policies: %+v", fallback)
	}
}

func TestCompileSnapshot_PrunesReactionsPublishesAndTriggers(t *testing.T) {
	t.Parallel()

	src := `
context shipping {
  event ShipmentReady v1
  event LabelCreated v1
  event ManifestQueued v1
  contract shipping.integration.label.v1
  contract shipping.integration.manifest.v1

  command PrepareShipment {
    emits ShipmentReady
  }
  actor Clerk {
    dispatches PrepareShipment
  }
  command CreateLabel {
    emits LabelCreated
  }
  command QueueManifest {
    emits ManifestQueued
  }

  on ShipmentReady {
    publishes shipping.integration.label.v1 via "Label Outbound ACL"
    publishes shipping.integration.manifest.v1 via "Manifest Outbound ACL"
  }

  on ShipmentReady {
    triggers LabelPolicy
    triggers ManifestPolicy
  }

  policy LabelPolicy {
    dispatches CreateLabel
  }

  policy ManifestPolicy {
    dispatches QueueManifest
  }
}

scenario "label-only" {
  flow shipping.PrepareShipment by Clerk -> succeeded {
    reaches shipping.ShipmentReady, shipping.LabelCreated
    publishes shipping.integration.label.v1
  }
}
`

	dir := t.TempDir()
	path := filepath.Join(dir, "reactions.choreo")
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

	nodes := make(map[string]bool)
	for _, n := range snap.Nodes {
		if n.FlowKey == "label-only" {
			nodes[n.Name] = true
		}
	}
	if !nodes["Label Outbound ACL"] || nodes["Manifest Outbound ACL"] {
		t.Fatalf("expected only label publish branch, got: %+v", nodes)
	}
	if !nodes["LabelPolicy"] || !nodes["LabelCreated"] || nodes["ManifestPolicy"] || nodes["ManifestQueued"] {
		t.Fatalf("expected only label trigger branch, got: %+v", nodes)
	}
}

func TestCompileSnapshot_BranchPruningEdgeCases(t *testing.T) {
	t.Parallel()

	src := `
context loans {
  external AuditAPI
  external EmailAPI

  projection loan_summaries {
    on LoanReturned
  }

  event LoanReturned v1
  event CopyRestocked v1
  event CopyQuarantined v1
  event NoticeLogged v1
  event ArchivedViaEvent v1
  contract loans.integration.a.v1
  contract loans.integration.b.v1

  command ReturnLoan {
    emits LoanReturned
  }
  actor Clerk {
    dispatches ReturnLoan
  }
  command RestockCopy { emits CopyRestocked }
  command QuarantineCopy { emits CopyQuarantined }
  command LogNotice { emits NoticeLogged }

  on LoanReturned {
    publishes loans.integration.a.v1 via "Out A"
    publishes loans.integration.b.v1 via "Out B"
  }

  on LoanReturned {
    triggers TrigA
    triggers TrigB
  }

  policy TrigA { dispatches RestockCopy }
  policy TrigB { dispatches QuarantineCopy }

  policy MultiPolicyA {
    on LoanReturned when "restock condition" { dispatches RestockCopy }
  }
  policy MultiPolicyB {
    on LoanReturned when "damage condition" { dispatches QuarantineCopy }
  }
  policy MultiPolicyC {
    on LoanReturned when "notice condition" { dispatches LogNotice }
  }
  policy MixedActionPolicy {
    on LoanReturned when "audit requested" {
      calls AuditAPI via "Audit ACL"
      calls EmailAPI via "Email ACL"
      dispatches LogNotice
    }
  }
}

context archive {
  external BillingAPI
  event ArchiveDone v1
  command DoArchive { emits ArchiveDone }
  policy SubA {
    on contract loans.integration.a.v1 via "Sub A ACL" when "archive condition" {
      dispatches DoArchive
    }
  }
  policy SubB {
    on contract loans.integration.a.v1 via "Sub B ACL" when "billing condition" {
      calls BillingAPI via "Billing Sub ACL"
    }
  }
  policy SubOtherContract {
    on contract loans.integration.b.v1 via "Sub B Contract ACL" {
      dispatches DoArchive
    }
  }
}

scenario "multi-match-and-projection" {
  flow loans.ReturnLoan by Clerk -> succeeded {
    reaches loans.LoanReturned, loans.CopyRestocked, loans.CopyQuarantined
  }
}

scenario "noop-emits-only-command" {
  flow loans.ReturnLoan by Clerk -> noop
}

scenario "bare-succeeded-emits-only-command" {
  flow loans.ReturnLoan by Clerk -> succeeded
}

scenario "publish-matched-via-subscriber-call" {
  flow loans.ReturnLoan by Clerk -> succeeded {
    reaches loans.LoanReturned
    calls BillingAPI
  }
}

scenario "mixed-policy-dispatch-only" {
  flow loans.ReturnLoan by Clerk -> succeeded {
    reaches loans.LoanReturned, loans.NoticeLogged
  }
}

scenario "mixed-policy-call-only" {
  flow loans.ReturnLoan by Clerk -> succeeded {
    reaches loans.LoanReturned
    calls AuditAPI
  }
}
`

	dir := t.TempDir()
	path := filepath.Join(dir, "edges.choreo")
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

	multi := flowNodes("multi-match-and-projection")
	if !multi["MultiPolicyA"] || !multi["MultiPolicyB"] || multi["MultiPolicyC"] || multi["MixedActionPolicy"] {
		t.Fatalf("multi-match should keep both matching policies and prune others: %+v", multi)
	}
	if !multi["loan_summaries"] {
		t.Fatalf("inline/subscribed projection must remain unfiltered when policies are pruned: %+v", multi)
	}

	noopNodes := flowNodes("noop-emits-only-command")
	if len(noopNodes) != 1 || !noopNodes["ReturnLoan"] {
		t.Fatalf("noop flow must emit only root command node, got: %+v", noopNodes)
	}

	bareNodes := flowNodes("bare-succeeded-emits-only-command")
	if len(bareNodes) != 1 || !bareNodes["ReturnLoan"] {
		t.Fatalf("bare succeeded flow without targets must not expand downstream nodes, got: %+v", bareNodes)
	}

	viaSubCall := flowNodes("publish-matched-via-subscriber-call")
	if !viaSubCall["Out A"] || viaSubCall["Out B"] || !viaSubCall["SubB"] || !viaSubCall["BillingAPI"] || viaSubCall["SubA"] {
		t.Fatalf("expected publish/subscriber narrowing via subscriber external call, got: %+v", viaSubCall)
	}

	dispatchOnly := flowNodes("mixed-policy-dispatch-only")
	if !dispatchOnly["MultiPolicyC"] || !dispatchOnly["MixedActionPolicy"] || !dispatchOnly["NoticeLogged"] || !dispatchOnly["AuditAPI"] || !dispatchOnly["EmailAPI"] {
		t.Fatalf("expected matching guarded rules to expand atomically (all actions kept): %+v", dispatchOnly)
	}
	if dispatchOnly["MultiPolicyA"] || dispatchOnly["MultiPolicyB"] {
		t.Fatalf("expected unmatched guarded siblings to be pruned: %+v", dispatchOnly)
	}

	callOnly := flowNodes("mixed-policy-call-only")
	if !callOnly["MixedActionPolicy"] || !callOnly["AuditAPI"] || !callOnly["EmailAPI"] || !callOnly["NoticeLogged"] {
		t.Fatalf("expected matching guarded rule to expand atomically (all actions kept): %+v", callOnly)
	}
	if callOnly["MultiPolicyA"] || callOnly["MultiPolicyB"] || callOnly["MultiPolicyC"] {
		t.Fatalf("expected unmatched guarded siblings to be pruned: %+v", callOnly)
	}

	t.Run("unreachable target fails loudly", func(t *testing.T) {
		t.Parallel()
		badSrc := src + `
scenario "unmatched-fallback-keeps-siblings" {
  flow loans.ReturnLoan by Clerk -> succeeded {
    reaches loans.LoanReturned, loans.ArchivedViaEvent
  }
}
`
		badWS := loadWorkspaceFromSource(t, "unreachable_edge.choreo", badSrc)
		_, badErr := spec.CompileSnapshot(badWS)
		if badErr == nil || !strings.Contains(badErr.Error(), "unreachable target") || !strings.Contains(badErr.Error(), "loans.ArchivedViaEvent") {
			t.Fatalf("expected unreachable target error naming loans.ArchivedViaEvent, got %v", badErr)
		}
	})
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
  flow loop.StartCycle by Clerk -> succeeded {
    reaches loop.CycleEvent
  }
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

func TestCompileSnapshot_PreservesProjectionOnlyReactions(t *testing.T) {
	t.Parallel()

	src := `
context ordering {
  projection order_summaries
  event OrderPlaced v1
  event OrderRejected v1
  contract ordering.integration.order_placed.v1
  contract ordering.integration.other.v1

  command PlaceOrder {
    emits OrderPlaced, OrderRejected
  }
  actor Customer {
    dispatches PlaceOrder
  }

  on OrderPlaced {
    projects order_summaries
  }
  on OrderPlaced {
    publishes ordering.integration.order_placed.v1 via "OrderPlaced Outbound ACL"
  }
  on OrderPlaced {
    publishes ordering.integration.other.v1 via "Other Outbound ACL"
  }
}

scenario "place-publish" {
  flow ordering.PlaceOrder by Customer -> succeeded {
    reaches ordering.OrderPlaced
    publishes ordering.integration.order_placed.v1
  }
}

scenario "place-event-only" {
  flow ordering.PlaceOrder by Customer -> succeeded {
    reaches ordering.OrderPlaced
  }
}

scenario "place-rejected-branch" {
  flow ordering.PlaceOrder by Customer -> succeeded {
    reaches ordering.OrderRejected
  }
}
`
	ws := loadWorkspaceFromSource(t, "proj_reaction.choreo", src)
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

	pub := flowNodes("place-publish")
	if !pub["order_summaries"] || !pub["OrderPlaced Outbound ACL"] {
		t.Fatalf("place-publish must preserve projection-only reaction alongside matched publish: %+v", pub)
	}
	if pub["Other Outbound ACL"] {
		t.Fatalf("place-publish should still prune unmatched sibling publish: %+v", pub)
	}

	evOnly := flowNodes("place-event-only")
	if !evOnly["order_summaries"] || !evOnly["OrderPlaced Outbound ACL"] || !evOnly["Other Outbound ACL"] {
		t.Fatalf("place-event-only must preserve projection and fall back to all sibling publishes: %+v", evOnly)
	}

	rej := flowNodes("place-rejected-branch")
	if rej["OrderPlaced"] || rej["order_summaries"] {
		t.Fatalf("projection-only reaction on OrderPlaced must not keep OrderPlaced when targeting OrderRejected: %+v", rej)
	}
}

func TestCompileSnapshot_PreservesMixedReactionProjectionAndPrunesPublish(t *testing.T) {
	t.Parallel()

	src := `
context shipping {
  projection shipment_board
  event ShipmentReady v1
  contract shipping.integration.label.v1
  contract shipping.integration.manifest.v1

  command PrepareShipment { emits ShipmentReady }
  actor Clerk { dispatches PrepareShipment }

  on ShipmentReady {
    projects shipment_board
    publishes shipping.integration.manifest.v1 via "Manifest Outbound ACL"
  }
  on ShipmentReady {
    publishes shipping.integration.label.v1 via "Label Outbound ACL"
  }
}

scenario "label-only" {
  flow shipping.PrepareShipment by Clerk -> succeeded {
    reaches shipping.ShipmentReady
    publishes shipping.integration.label.v1
  }
}
`
	ws := loadWorkspaceFromSource(t, "mixed_proj_reaction.choreo", src)
	snap, err := spec.CompileSnapshot(ws)
	if err != nil {
		t.Fatalf("CompileSnapshot: %v", err)
	}

	nodes := make(map[string]bool)
	for _, n := range snap.Nodes {
		if n.FlowKey == "label-only" {
			nodes[n.Name] = true
		}
	}
	if !nodes["shipment_board"] || !nodes["Label Outbound ACL"] {
		t.Fatalf("expected projection and matched label publish, got: %+v", nodes)
	}
	if nodes["Manifest Outbound ACL"] {
		t.Fatalf("expected unmatched manifest publish from mixed reaction to be pruned, got: %+v", nodes)
	}
}

func TestCompilePreviewSnapshot_SynthesizesUncoveredInitiatorEntries(t *testing.T) {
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
  flow orders.CancelOrder by Customer -> succeeded {
    reaches orders.OrderCanceled
  }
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
			t.Fatalf("expected declared Customer flow and synthesized Stripe flow (customer=%t stripe=%t), nodes=%+v", sawCustomerFlow, sawSynthStripe, snap.Nodes)
		}
		for _, f := range snap.Flows {
			if f.FlowKey == "customer-cancel" && f.Synthesized {
				t.Fatalf("declared flow must not be synthesized: %+v", f)
			}
			if f.FlowKey == "" && !f.Synthesized {
				t.Fatalf("uncovered flow must be marked synthesized: %+v", f)
			}
		}
		strictRep, err := spec.Verify(ws, strictSnap, spec.VerifyConfig{AllowUnexercised: true})
		if err != nil {
			t.Fatalf("Verify(strictSnap): %v", err)
		}
		if !strictRep.OK {
			t.Fatalf("expected strict snapshot to verify cleanly with AllowUnexercised, got %+v", strictRep.Mismatches)
		}
		rep, err := spec.Verify(ws, snap, spec.VerifyConfig{})
		if err != nil {
			t.Fatalf("Verify(previewSnap): %v", err)
		}
		if rep.OK || len(rep.Mismatches) != 1 || rep.Mismatches[0].Kind != "undeclared-flow" {
			t.Fatalf("expected preview snapshot with synthesized blank flowKey to report undeclared-flow, got %+v", rep.Mismatches)
		}
	})

	t.Run("external covered synthesizes actor and second external", func(t *testing.T) {
		t.Parallel()
		src := `
context orders {
  event OrderCanceled v1
  command CancelOrder { emits OrderCanceled }
  actor Customer { dispatches CancelOrder }
  external Stripe { dispatches CancelOrder via "Stripe Cancel ACL" }
  external Adyen { dispatches CancelOrder via "Adyen Cancel ACL" }
}
scenario "stripe-cancel" {
  flow orders.CancelOrder from Stripe -> succeeded {
    reaches orders.OrderCanceled
  }
}
`
		ws := loadWorkspaceFromSource(t, "dual_ext_covered.choreo", src)
		snap, err := spec.CompilePreviewSnapshot(ws)
		if err != nil {
			t.Fatalf("CompilePreviewSnapshot: %v", err)
		}
		var sawStripeFlow, sawSynthCustomer, sawSynthAdyen bool
		for _, n := range snap.Nodes {
			if n.Kind == choreo.KindCommand && n.Name == "CancelOrder" {
				if n.FlowKey == "stripe-cancel" && n.External == "Stripe" && !n.Synthesized {
					sawStripeFlow = true
				}
				if n.FlowKey == "" && n.Actor == "Customer" && n.Synthesized {
					sawSynthCustomer = true
				}
				if n.FlowKey == "" && n.External == "Adyen" && n.Synthesized {
					sawSynthAdyen = true
				}
			}
		}
		if !sawStripeFlow || !sawSynthCustomer || !sawSynthAdyen {
			t.Fatalf("expected declared Stripe flow + synthesized Customer and Adyen (stripe=%t customer=%t adyen=%t), nodes=%+v", sawStripeFlow, sawSynthCustomer, sawSynthAdyen, snap.Nodes)
		}
	})

	t.Run("one actor covered synthesizes uncovered actor only", func(t *testing.T) {
		t.Parallel()
		src := `
context orders {
  event OrderCanceled v1
  command CancelOrder { emits OrderCanceled }
  actor Customer { dispatches CancelOrder }
  actor SupportAgent { dispatches CancelOrder }
}
scenario "agent-cancel" {
  flow orders.CancelOrder by SupportAgent -> succeeded {
    reaches orders.OrderCanceled
  }
}
`
		ws := loadWorkspaceFromSource(t, "dual_actors.choreo", src)
		snap, err := spec.CompilePreviewSnapshot(ws)
		if err != nil {
			t.Fatalf("CompilePreviewSnapshot: %v", err)
		}
		var synthActors []string
		for _, n := range snap.Nodes {
			if n.Kind == choreo.KindCommand && n.Name == "CancelOrder" && n.FlowKey == "" && n.Synthesized {
				synthActors = append(synthActors, n.Actor)
			}
		}
		if len(synthActors) != 1 || synthActors[0] != "Customer" {
			t.Fatalf("expected single synthesized Customer entry, got %v (nodes=%+v)", synthActors, snap.Nodes)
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
  flow orders.CancelOrder by Stripe -> succeeded {
    reaches orders.OrderCanceled
  }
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
  flow orders.CancelOrder by Customer -> rejected
}
`
		ws := loadWorkspaceFromSource(t, "rejected_actor.choreo", src)

		strictSnap, err := spec.CompileSnapshot(ws)
		if err != nil {
			t.Fatalf("CompileSnapshot: %v", err)
		}
		if len(strictSnap.Flows) != 1 || strictSnap.Flows[0].FlowKey != "customer-rejected" || strictSnap.Flows[0].Synthesized {
			t.Fatalf("expected CompileSnapshot to emit only declared rejected flow, got %+v", strictSnap.Flows)
		}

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

	t.Run("unspecified initiator covers actor group and synthesizes external", func(t *testing.T) {
		t.Parallel()
		src := `
context orders {
  event OrderCanceled v1
  command CancelOrder { emits OrderCanceled }
  actor Customer { dispatches CancelOrder }
  external Stripe { dispatches CancelOrder via "Stripe Cancel ACL" }
}
scenario "unspecified-rejected" {
  flow orders.CancelOrder -> rejected
}
`
		ws := loadWorkspaceFromSource(t, "unspecified_rejected.choreo", src)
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
  flow orders.CancelOrder by Customer -> rejected
}
`
	ws := loadWorkspaceFromSource(t, "all_kinds_synth.choreo", src)
	snap, err := spec.CompilePreviewSnapshot(ws)
	if err != nil {
		t.Fatalf("CompilePreviewSnapshot: %v", err)
	}

	var synthTraceID string
	var declaredTraceID string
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
		if n.TraceID != synthTraceID {
			t.Fatalf("unexpected node trace: %+v", n)
		}
		if !n.Synthesized {
			t.Fatalf("synthesized flow node missing Synthesized=true: %+v", n)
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
