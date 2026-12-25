package spec_test

import (
	"bytes"
	"strings"
	"testing"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/choreo/diff"
	"eventsalsa.dev/choreo/lint"
	"eventsalsa.dev/choreo/spec"
)

func TestScenarioStep_ParseErrorsForRemovedAndInvalidSyntax(t *testing.T) {
	t.Parallel()

	baseCtx := `context ordering {
  event OrderPlaced v1
  command PlaceOrder { emits OrderPlaced }
  actor Customer { dispatches PlaceOrder }
  external Stripe { dispatches PlaceOrder via "Stripe ACL" }
}
`
	cases := []struct {
		name    string
		scen    string
		wantSub string
	}{
		{
			name:    "removed_flow_keyword",
			scen:    `scenario "s" { flow ordering.PlaceOrder by Customer }`,
			wantSub: "'flow' syntax has been removed",
		},
		{
			name:    "removed_reaches_keyword",
			scen:    `scenario "s" { step ordering.PlaceOrder by Customer { reaches ordering.OrderPlaced } }`,
			wantSub: `"reaches" statement has been removed`,
		},
		{
			name:    "removed_publishes_keyword",
			scen:    `scenario "s" { step ordering.PlaceOrder by Customer { publishes ordering.integration.v1 } }`,
			wantSub: `"publishes" statement has been removed`,
		},
		{
			name:    "removed_calls_keyword",
			scen:    `scenario "s" { step ordering.PlaceOrder by Customer { calls Stripe } }`,
			wantSub: `"calls" statement has been removed`,
		},
		{
			name:    "removed_arrow_succeeded",
			scen:    `scenario "s" { step ordering.PlaceOrder by Customer -> succeeded }`,
			wantSub: "'-> succeeded' has been removed",
		},
		{
			name:    "removed_rule_arrow_succeeded",
			scen:    `scenario "s" { step ordering.PlaceOrder by Customer { ordering.Other -> succeeded } }`,
			wantSub: "'-> succeeded' has been removed",
		},
		{
			name:    "missing_initiator",
			scen:    `scenario "s" { step ordering.PlaceOrder }`,
			wantSub: "requires an initiator",
		},
		{
			name:    "dual_initiator_by_and_from",
			scen:    `scenario "s" { step ordering.PlaceOrder by Customer from Stripe }`,
			wantSub: "must declare exactly one initiator",
		},
		{
			name:    "duplicate_by_initiator",
			scen:    `scenario "s" { step ordering.PlaceOrder by Customer by Customer }`,
			wantSub: "must declare exactly one initiator",
		},
		{
			name:    "blank_when_guard",
			scen:    `scenario "s" { step ordering.PlaceOrder by Customer { ordering.Pol when "   " } }`,
			wantSub: "'when' condition must not be empty",
		},
		{
			name:    "cannot_combine_rejected_with_event",
			scen:    `scenario "s" { step ordering.PlaceOrder by Customer -> OrderPlaced, rejected }`,
			wantSub: "cannot combine \"rejected\"",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, diags := spec.ParseFile(tc.name+".choreo", []byte(baseCtx+tc.scen+"\n"))
			var matched bool
			for _, d := range diags {
				if d.Code == "CHOREO001" && strings.Contains(d.Message, tc.wantSub) {
					matched = true
				}
			}
			if !matched {
				t.Fatalf("expected CHOREO001 containing %q, got %+v", tc.wantSub, diags)
			}
		})
	}
}

func TestScenarioStep_SemanticValidationLintAndCompile(t *testing.T) {
	t.Parallel()

	baseCtx := `context ordering {
  event OrderPlaced v1
  event OrderSaved v1
  event OrderFinished v1
  command PlaceOrder { emits OrderPlaced, OrderSaved }
  command FinishOrder { emits OrderFinished }
  actor Customer { dispatches PlaceOrder }
  external Stripe
  policy ReviewPolicy {
    on OrderPlaced when "vip review" {
      calls Stripe via "Stripe ACL"
      dispatches FinishOrder
    }
  }
}
`
	cases := []struct {
		name     string
		scen     string
		wantCode string
		wantErr  string
	}{
		{
			name:     "entry_multi_emit_omitted",
			scen:     `scenario "s" { step ordering.PlaceOrder by Customer }`,
			wantCode: "CHOREO004",
			wantErr:  "emits 2 events",
		},
		{
			name:     "entry_duplicate_emit",
			scen:     `scenario "s" { step ordering.PlaceOrder by Customer -> OrderPlaced, OrderPlaced }`,
			wantCode: "CHOREO002",
			wantErr:  "duplicate emitted event",
		},
		{
			name:     "entry_unknown_emit",
			scen:     `scenario "s" { step ordering.PlaceOrder by Customer -> OrderFinished }`,
			wantCode: "CHOREO004",
			wantErr:  "does not emit \"OrderFinished\"",
		},
		{
			name:     "entry_rejected_with_body",
			scen:     `scenario "s" { step ordering.PlaceOrder by Customer -> rejected { ordering.Stripe -> rejected } }`,
			wantCode: "CHOREO004",
			wantErr:  "cannot declare emits or rules",
		},
		{
			name:     "entry_noop_with_body",
			scen:     `scenario "s" { step ordering.PlaceOrder by Customer -> noop {} }`,
			wantCode: "CHOREO004",
			wantErr:  "cannot declare emits or rules",
		},
		{
			name:     "empty_rule_body",
			scen:     `scenario "s" { step ordering.PlaceOrder by Customer -> OrderPlaced {} }`,
			wantCode: "CHOREO004",
			wantErr:  "empty body block",
		},
		{
			name:     "repeat_entry_command_in_body",
			scen:     `scenario "s" { step ordering.PlaceOrder by Customer -> OrderPlaced { ordering.PlaceOrder -> OrderSaved } }`,
			wantCode: "CHOREO004",
			wantErr:  "cannot repeat entry command",
		},
		{
			name:     "duplicate_command_rule",
			scen:     `scenario "s" { step ordering.PlaceOrder by Customer -> OrderPlaced { ordering.ReviewPolicy when "vip review"; ordering.FinishOrder -> OrderFinished; ordering.FinishOrder -> noop } }`,
			wantCode: "CHOREO002",
			wantErr:  "duplicate rule for command ordering.FinishOrder",
		},
		{
			name:     "duplicate_policy_when_rule",
			scen:     `scenario "s" { step ordering.PlaceOrder by Customer -> OrderPlaced { ordering.ReviewPolicy when "vip review"; ordering.ReviewPolicy when "vip review" } }`,
			wantCode: "CHOREO002",
			wantErr:  "duplicate 'when \"vip review\"' rule",
		},
		{
			name:     "unknown_policy_guard",
			scen:     `scenario "s" { step ordering.PlaceOrder by Customer -> OrderPlaced { ordering.ReviewPolicy when "nope" } }`,
			wantCode: "CHOREO003",
			wantErr:  "has no rule with guard \"nope\"",
		},
		{
			name:     "invalid_external_rule_noop",
			scen:     `scenario "s" { step ordering.PlaceOrder by Customer -> OrderPlaced { ordering.Stripe -> noop } }`,
			wantCode: "CHOREO004",
			wantErr:  "only supports '-> rejected'",
		},
		{
			name:     "invalid_policy_rule_emits",
			scen:     `scenario "s" { step ordering.PlaceOrder by Customer -> OrderPlaced { ordering.ReviewPolicy -> OrderFinished } }`,
			wantCode: "CHOREO004",
			wantErr:  "only supports '-> rejected' or 'when",
		},
		{
			name:     "invalid_command_rule_when",
			scen:     `scenario "s" { step ordering.PlaceOrder by Customer -> OrderPlaced { ordering.FinishOrder when "x" } }`,
			wantCode: "CHOREO004",
			wantErr:  "cannot use 'when' rule",
		},
		{
			name:     "unused_external_rule_fails_compile",
			scen:     `scenario "s" { step ordering.PlaceOrder by Customer -> OrderPlaced { ordering.Stripe -> rejected } }`,
			wantCode: "",
			wantErr:  "unused step rule for external ordering.Stripe",
		},
		{
			name:     "unused_command_rule_fails_compile",
			scen:     `scenario "s" { step ordering.PlaceOrder by Customer -> OrderPlaced { ordering.FinishOrder -> rejected } }`,
			wantCode: "",
			wantErr:  "unused step rule for command ordering.FinishOrder",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ws := loadWorkspaceFromSource(t, tc.name+".choreo", baseCtx+tc.scen+"\n")
			if tc.wantCode != "" {
				diags, lintErr := lint.Analyze(ws, lint.Config{})
				if lintErr != nil {
					t.Fatalf("lint.Analyze: %v", lintErr)
				}
				var found bool
				for _, d := range diags {
					if d.Code == tc.wantCode && d.Severity == spec.SeverityError {
						found = true
					}
				}
				if !found {
					t.Fatalf("expected lint error %s, got %+v", tc.wantCode, diags)
				}
			}
			_, err := spec.CompileSnapshot(ws)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("CompileSnapshot err = %v, want substring %q", err, tc.wantErr)
			}
		})
	}
}

func TestScenarioStep_DownstreamFailuresAndStructuralParity_Issue531(t *testing.T) {
	t.Parallel()

	src := `context payments {
  event ChargeRequested v1
  event PaymentSettled v1
  event PaymentCompensated v1
  external Stripe
  command RequestCharge { emits ChargeRequested }
  command SettlePayment { emits PaymentSettled }
  command CompensatePayment { emits PaymentCompensated }
  actor Customer { dispatches RequestCharge }
  policy ChargePolicy {
    on ChargeRequested {
      calls Stripe via "Stripe Charge ACL"
      dispatches CompensatePayment
    }
  }
  policy SettlementPolicy {
    on ChargeRequested {
      calls Stripe via "Stripe Settle ACL"
      dispatches SettlePayment
    }
  }
}

scenario "external-rejected-compensating" {
  step payments.RequestCharge by Customer {
    payments.Stripe -> rejected
  }
}

scenario "policy-rejected-stops-non-rejected-siblings" {
  step payments.RequestCharge by Customer {
    payments.ChargePolicy -> rejected
    payments.SettlementPolicy -> rejected
    payments.SettlePayment -> rejected
  }
}

scenario "downstream-cmd-rejected-and-noop" {
  step payments.RequestCharge by Customer {
    payments.CompensatePayment -> rejected
    payments.SettlePayment -> noop
  }
}
`
	ws := loadWorkspaceFromSource(t, "downstream_failures.choreo", src)
	compiled, err := spec.CompileSnapshot(ws)
	if err != nil {
		t.Fatalf("CompileSnapshot: %v", err)
	}

	// Verify #1: external -> rejected marks both outbound ACL and external rejected while policy succeeds and runs sibling dispatch.
	nodeOutcome := func(flowKey string, kind choreo.NodeKind, name string) (choreo.Outcome, bool) {
		for _, n := range compiled.Nodes {
			if n.FlowKey == flowKey && n.Kind == kind && n.Name == name {
				return n.Outcome, true
			}
		}
		return "", false
	}
	if out, ok := nodeOutcome("external-rejected-compensating", choreo.KindPolicy, "ChargePolicy"); !ok || out != choreo.OutcomeSucceeded {
		t.Fatalf("ChargePolicy outcome = (%q, %t), want succeeded", out, ok)
	}
	if out, ok := nodeOutcome("external-rejected-compensating", choreo.KindBoundary, "Stripe Charge ACL"); !ok || out != choreo.OutcomeRejected {
		t.Fatalf("Stripe Charge ACL outcome = (%q, %t), want rejected", out, ok)
	}
	if out, ok := nodeOutcome("external-rejected-compensating", choreo.KindExternal, "Stripe"); !ok || out != choreo.OutcomeRejected {
		t.Fatalf("Stripe outcome = (%q, %t), want rejected", out, ok)
	}
	if out, ok := nodeOutcome("external-rejected-compensating", choreo.KindCommand, "CompensatePayment"); !ok || out != choreo.OutcomeSucceeded {
		t.Fatalf("CompensatePayment compensating sibling outcome = (%q, %t), want succeeded", out, ok)
	}

	// Verify #2: policy -> rejected skips non-rejected siblings and emits explicitly rejected child command.
	if out, ok := nodeOutcome("policy-rejected-stops-non-rejected-siblings", choreo.KindPolicy, "ChargePolicy"); !ok || out != choreo.OutcomeRejected {
		t.Fatalf("ChargePolicy outcome = (%q, %t), want rejected", out, ok)
	}
	if _, ok := nodeOutcome("policy-rejected-stops-non-rejected-siblings", choreo.KindCommand, "CompensatePayment"); ok {
		t.Fatal("non-rejected sibling CompensatePayment must be skipped under rejected ChargePolicy")
	}
	if out, ok := nodeOutcome("policy-rejected-stops-non-rejected-siblings", choreo.KindCommand, "SettlePayment"); !ok || out != choreo.OutcomeRejected {
		t.Fatalf("explicitly rejected child SettlePayment outcome = (%q, %t), want rejected", out, ok)
	}
	if _, ok := nodeOutcome("policy-rejected-stops-non-rejected-siblings", choreo.KindEvent, "PaymentSettled"); ok {
		t.Fatal("rejected downstream command must emit zero events")
	}

	// Verify #3: downstream cmd -> rejected and -> noop.
	if out, ok := nodeOutcome("downstream-cmd-rejected-and-noop", choreo.KindCommand, "CompensatePayment"); !ok || out != choreo.OutcomeRejected {
		t.Fatalf("CompensatePayment outcome = (%q, %t), want rejected", out, ok)
	}
	if out, ok := nodeOutcome("downstream-cmd-rejected-and-noop", choreo.KindCommand, "SettlePayment"); !ok || out != choreo.OutcomeSucceeded {
		t.Fatalf("SettlePayment noop outcome = (%q, %t), want succeeded", out, ok)
	}
	if _, ok := nodeOutcome("downstream-cmd-rejected-and-noop", choreo.KindEvent, "PaymentSettled"); ok {
		t.Fatal("noop downstream command must emit zero events")
	}

	// Verify spec.Verify passes with 0 mismatches AND diff.Compare(..., WithStructural()) yields +0/-0/~0.
	rep, err := spec.Verify(ws, compiled, spec.VerifyConfig{})
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if !rep.OK {
		t.Fatalf("expected Verify OK on compiled downstream failures, got %+v", rep.Mismatches)
	}

	d, err := diff.Compare(compiled, compiled, diff.WithStructural())
	if err != nil {
		t.Fatalf("diff.Compare: %v", err)
	}
	if d.Summary.AddedNodes != 0 || d.Summary.RemovedNodes != 0 || d.Summary.ChangedNodes != 0 {
		t.Fatalf("expected 0 structural diff, got %+v", d.Summary)
	}
}

func TestScenarioStep_WrongBranchAndDuplicateSameCommandSteps_Issue315(t *testing.T) {
	t.Parallel()

	src := `context payments {
  event PaymentCaptured v1
  event PaymentDeclined v1
  command CollectPayment { emits PaymentCaptured, PaymentDeclined }
  actor Cashier { dispatches CollectPayment }
}

scenario "captured-only" {
  step payments.CollectPayment by Cashier -> PaymentCaptured
}

scenario "two-branches" {
  step payments.CollectPayment by Cashier -> PaymentCaptured
  step payments.CollectPayment by Cashier -> PaymentDeclined
}
`
	ws := loadWorkspaceFromSource(t, "wrong_branch.choreo", src)

	// Standalone wrong branch: PaymentDeclined executed when PaymentCaptured declared.
	wrongSnap, err := choreo.Canonicalize([]choreo.RawNode{
		{ID: "c1", TraceID: "t1", FlowKey: "captured-only", Actor: "Cashier", BC: "payments", Kind: choreo.KindCommand, Name: "CollectPayment", Outcome: choreo.OutcomeSucceeded},
		{ID: "e1", ParentID: "c1", TraceID: "t1", FlowKey: "captured-only", BC: "payments", Kind: choreo.KindEvent, Name: "PaymentDeclined", Outcome: choreo.OutcomeSucceeded, Metadata: map[string]any{"eventVersion": 1}},
		{ID: "c2", TraceID: "t2", FlowKey: "two-branches", Actor: "Cashier", BC: "payments", Kind: choreo.KindCommand, Name: "CollectPayment", Outcome: choreo.OutcomeSucceeded},
		{ID: "e2", ParentID: "c2", TraceID: "t2", FlowKey: "two-branches", BC: "payments", Kind: choreo.KindEvent, Name: "PaymentCaptured", Outcome: choreo.OutcomeSucceeded, Metadata: map[string]any{"eventVersion": 1}},
		{ID: "c3", TraceID: "t3", FlowKey: "two-branches", Actor: "Cashier", BC: "payments", Kind: choreo.KindCommand, Name: "CollectPayment", Outcome: choreo.OutcomeSucceeded},
		{ID: "e3", ParentID: "c3", TraceID: "t3", FlowKey: "two-branches", BC: "payments", Kind: choreo.KindEvent, Name: "PaymentDeclined", Outcome: choreo.OutcomeSucceeded, Metadata: map[string]any{"eventVersion": 1}},
	})
	if err != nil {
		t.Fatalf("Canonicalize wrongSnap: %v", err)
	}
	rep, err := spec.Verify(ws, wrongSnap, spec.VerifyConfig{})
	if err != nil {
		t.Fatalf("Verify wrongSnap: %v", err)
	}
	if rep.OK {
		t.Fatal("expected Verify to reject wrong multi-emit branch in captured-only")
	}
	var sawWrongBranch bool
	for _, mm := range rep.Mismatches {
		if mm.Kind == "scenario-mismatch" && strings.Contains(mm.Element, "captured-only") && strings.Contains(mm.Detail, "PaymentCaptured") {
			sawWrongBranch = true
		}
	}
	if !sawWrongBranch {
		t.Fatalf("expected scenario-mismatch naming PaymentCaptured in captured-only, got %+v", rep.Mismatches)
	}

	// Duplicate same-command steps match 1-to-1 cleanly when both branches run.
	compiled, err := spec.CompileSnapshot(ws)
	if err != nil {
		t.Fatalf("CompileSnapshot: %v", err)
	}
	okRep, err := spec.Verify(ws, compiled, spec.VerifyConfig{})
	if err != nil {
		t.Fatalf("Verify compiled: %v", err)
	}
	if !okRep.OK {
		t.Fatalf("expected 1-to-1 match on duplicate same-command steps, got %+v", okRep.Mismatches)
	}
}

func TestScenarioStep_FormatRoundTripIdempotent(t *testing.T) {
	t.Parallel()

	src := `context payments{event E1 v1;event E2 v1;external Stripe;command Pay{emits E1,E2};actor User{dispatches Pay};policy P{on E1 when "vip"{calls Stripe via "Stripe ACL"}}}
scenario "combo"{step payments.Pay by User->E1{payments.P when "vip";payments.Stripe->rejected}}
`
	first, err := spec.FormatSource("combo.choreo", []byte(src))
	if err != nil {
		t.Fatalf("FormatSource first: %v", err)
	}
	second, err := spec.FormatSource("combo.choreo", first)
	if err != nil {
		t.Fatalf("FormatSource second: %v", err)
	}
	if !bytes.Equal(first, second) {
		t.Fatalf("FormatSource not idempotent:\nfirst:\n%s\nsecond:\n%s", first, second)
	}
	got := string(first)
	for _, want := range []string{
		`step payments.Pay by User -> E1 {`,
		`payments.P when "vip"`,
		`payments.Stripe -> rejected`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("formatted output missing %q:\n%s", want, got)
		}
	}
}

func TestScenarioStep_PreviewExpandsMultiEmitAndGuards_Issue526(t *testing.T) {
	t.Parallel()

	src := `context payments {
  event PaymentCaptured v1
  event PaymentDeclined v1
  event VipAudited v1
  command CollectPayment { emits PaymentCaptured, PaymentDeclined }
  command AuditVip { emits VipAudited }
  actor Customer { dispatches CollectPayment }
  actor SupportAgent { dispatches CollectPayment }
  external Stripe { dispatches CollectPayment via "Stripe ACL" }
  external Adyen { dispatches CollectPayment via "Adyen ACL" }
  policy VipPolicy {
    on PaymentCaptured when "vip" {
      dispatches AuditVip
    }
  }
}
`
	ws := loadWorkspaceFromSource(t, "preview_full.choreo", src)
	snap, err := spec.CompilePreviewSnapshot(ws)
	if err != nil {
		t.Fatalf("CompilePreviewSnapshot: %v", err)
	}
	if len(snap.Flows) != 4 {
		t.Fatalf("expected 4 distinct synthesized flows (2 actors + 2 externals), got %d: %+v", len(snap.Flows), snap.Flows)
	}
	for _, f := range snap.Flows {
		if !f.Synthesized {
			t.Fatalf("expected Synthesized=true on preview flow: %+v", f)
		}
		var hasCap, hasDec, hasVip bool
		for _, n := range snap.Nodes {
			if n.TraceID != f.TraceID {
				continue
			}
			switch n.Name {
			case "PaymentCaptured":
				hasCap = true
			case "PaymentDeclined":
				hasDec = true
			case "VipAudited":
				hasVip = true
			}
		}
		if !hasCap || !hasDec || !hasVip {
			t.Fatalf("synthesized flow %+v did not expand all multi-emit and guarded nodes (cap=%t dec=%t vip=%t)", f, hasCap, hasDec, hasVip)
		}
	}
}
