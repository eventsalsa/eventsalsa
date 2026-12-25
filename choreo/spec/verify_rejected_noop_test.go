package spec_test

import (
	"strings"
	"testing"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/choreo/spec"
)

func TestVerify_RejectedFlowForbidsDownstreamEmissions(t *testing.T) {
	t.Parallel()

	src := `context loans {
  event LoanCanceled v1

  command CancelLoan {
    rejects "already closed"
    emits LoanCanceled
  }

  command HandleWebhook {
    emits LoanCanceled
  }

  actor Customer {
    dispatches CancelLoan
  }

  external Webhook {
    dispatches HandleWebhook via "Webhook Inbound ACL"
  }
}

scenario "cancel-rejected" {
  flow loans.CancelLoan by Customer -> rejected
}

scenario "webhook-rejected" {
  flow loans.HandleWebhook from Webhook -> rejected
}
`
	f, diags := spec.ParseFile("rejected.choreo", []byte(src))
	if len(diags) > 0 {
		t.Fatalf("unexpected parse diagnostics: %+v", diags)
	}
	ws := spec.MergeFiles("", f)

	cleanSnap, err := choreo.Canonicalize([]choreo.RawNode{
		{ID: "c1", TraceID: "t1", FlowKey: "cancel-rejected", Actor: "Customer", BC: "loans", Kind: choreo.KindCommand, Name: "CancelLoan", Outcome: choreo.OutcomeRejected},
		{ID: "ext", TraceID: "t2", FlowKey: "webhook-rejected", Kind: choreo.KindExternal, Name: "Webhook", Outcome: choreo.OutcomeSucceeded},
		{ID: "in", ParentID: "ext", TraceID: "t2", FlowKey: "webhook-rejected", BC: "loans", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryInboundACL, Name: "Webhook Inbound ACL", External: "Webhook", Outcome: choreo.OutcomeSucceeded},
		{ID: "c2", ParentID: "in", TraceID: "t2", FlowKey: "webhook-rejected", External: "Webhook", BC: "loans", Kind: choreo.KindCommand, Name: "HandleWebhook", Outcome: choreo.OutcomeRejected},
	})
	if err != nil {
		t.Fatalf("Canonicalize cleanSnap: %v", err)
	}
	cleanRep, err := spec.Verify(ws, cleanSnap, spec.VerifyConfig{AllowUnexercised: true})
	if err != nil {
		t.Fatalf("Verify cleanSnap: %v", err)
	}
	if !cleanRep.OK {
		t.Fatalf("expected clean rejected flows to pass, got %+v", cleanRep.Mismatches)
	}

	cases := []struct {
		name  string
		extra choreo.RawNode
	}{
		{name: "emits event", extra: choreo.RawNode{ID: "x", ParentID: "c1", TraceID: "t1", FlowKey: "cancel-rejected", BC: "loans", Kind: choreo.KindEvent, Name: "LoanCanceled", Outcome: choreo.OutcomeSucceeded}},
		{name: "emits projection", extra: choreo.RawNode{ID: "x", ParentID: "c1", TraceID: "t1", FlowKey: "cancel-rejected", BC: "loans", Kind: choreo.KindProjection, Name: "views", Outcome: choreo.OutcomeSucceeded}},
		{name: "emits policy", extra: choreo.RawNode{ID: "x", ParentID: "c1", TraceID: "t1", FlowKey: "cancel-rejected", BC: "loans", Kind: choreo.KindPolicy, Name: "P", Outcome: choreo.OutcomeSucceeded}},
		{name: "emits outbound acl", extra: choreo.RawNode{ID: "x", ParentID: "c1", TraceID: "t1", FlowKey: "cancel-rejected", BC: "loans", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryOutboundACL, Name: "Out", Contract: "loans.c.v1", Outcome: choreo.OutcomeSucceeded}},
		{name: "emits integration event", extra: choreo.RawNode{ID: "x", ParentID: "c1", TraceID: "t1", FlowKey: "cancel-rejected", BC: "loans", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryIntegrationEvent, Name: "Ev", Contract: "loans.c.v1", Outcome: choreo.OutcomeSucceeded}},
		{name: "emits child command", extra: choreo.RawNode{ID: "x", ParentID: "c1", TraceID: "t1", FlowKey: "cancel-rejected", BC: "loans", Kind: choreo.KindCommand, Name: "Inner", Outcome: choreo.OutcomeSucceeded}},
		{name: "direct outbound external call", extra: choreo.RawNode{ID: "x", ParentID: "c1", TraceID: "t1", FlowKey: "cancel-rejected", Kind: choreo.KindExternal, Name: "Webhook", Outcome: choreo.OutcomeSucceeded}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			nodes := []choreo.RawNode{
				{ID: "c1", TraceID: "t1", FlowKey: "cancel-rejected", Actor: "Customer", BC: "loans", Kind: choreo.KindCommand, Name: "CancelLoan", Outcome: choreo.OutcomeRejected},
				{ID: "ext", TraceID: "t2", FlowKey: "webhook-rejected", Kind: choreo.KindExternal, Name: "Webhook", Outcome: choreo.OutcomeSucceeded},
				{ID: "in", ParentID: "ext", TraceID: "t2", FlowKey: "webhook-rejected", BC: "loans", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryInboundACL, Name: "Webhook Inbound ACL", External: "Webhook", Outcome: choreo.OutcomeSucceeded},
				{ID: "c2", ParentID: "in", TraceID: "t2", FlowKey: "webhook-rejected", External: "Webhook", BC: "loans", Kind: choreo.KindCommand, Name: "HandleWebhook", Outcome: choreo.OutcomeRejected},
				tc.extra,
			}
			snap, cErr := choreo.Canonicalize(nodes)
			if cErr != nil {
				t.Fatalf("Canonicalize: %v", cErr)
			}
			rep, vErr := spec.Verify(ws, snap, spec.VerifyConfig{AllowUnexercised: true})
			if vErr != nil {
				t.Fatalf("Verify: %v", vErr)
			}
			if rep.OK {
				t.Fatalf("expected Verify to fail for rejected flow %s", tc.name)
			}
			var sawRejectedDetail bool
			for _, mm := range rep.Mismatches {
				if mm.Kind == "scenario-mismatch" && strings.Contains(mm.Detail, "rejected flow emitted") {
					sawRejectedDetail = true
					break
				}
			}
			if !sawRejectedDetail {
				t.Fatalf("expected rejected flow mismatch detail, got %+v", rep.Mismatches)
			}
		})
	}
}

func TestVerify_NoopSiblingBareInitiatorMatching(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		specSrc  string
		rawNodes []choreo.RawNode
		wantOK   bool
	}{
		{
			name: "bare_succeeded_with_actor_noop",
			specSrc: `context loans {
  event LoanCanceled v1
  command CancelLoan { emits LoanCanceled }
  actor Customer { dispatches CancelLoan }
}
scenario "mixed" {
  flow loans.CancelLoan -> succeeded { reaches loans.LoanCanceled }
  flow loans.CancelLoan by Customer -> noop
}
`,
			rawNodes: []choreo.RawNode{
				{ID: "s1", TraceID: "t1", FlowKey: "mixed", Actor: "Customer", BC: "loans", Kind: choreo.KindCommand, Name: "CancelLoan", Outcome: choreo.OutcomeSucceeded},
				{ID: "e1", ParentID: "s1", TraceID: "t1", FlowKey: "mixed", BC: "loans", Kind: choreo.KindEvent, Name: "LoanCanceled", Outcome: choreo.OutcomeSucceeded, Metadata: map[string]any{"eventVersion": 1}},
				{ID: "n1", TraceID: "t2", FlowKey: "mixed", Actor: "Customer", BC: "loans", Kind: choreo.KindCommand, Name: "CancelLoan", Outcome: choreo.OutcomeSucceeded},
			},
			wantOK: true,
		},
		{
			name: "actor_succeeded_with_bare_noop",
			specSrc: `context loans {
  event LoanCanceled v1
  command CancelLoan { emits LoanCanceled }
  actor Customer { dispatches CancelLoan }
}
scenario "mixed" {
  flow loans.CancelLoan by Customer -> succeeded { reaches loans.LoanCanceled }
  flow loans.CancelLoan -> noop
}
`,
			rawNodes: []choreo.RawNode{
				{ID: "s1", TraceID: "t1", FlowKey: "mixed", Actor: "Customer", BC: "loans", Kind: choreo.KindCommand, Name: "CancelLoan", Outcome: choreo.OutcomeSucceeded},
				{ID: "e1", ParentID: "s1", TraceID: "t1", FlowKey: "mixed", BC: "loans", Kind: choreo.KindEvent, Name: "LoanCanceled", Outcome: choreo.OutcomeSucceeded, Metadata: map[string]any{"eventVersion": 1}},
				{ID: "n1", TraceID: "t2", FlowKey: "mixed", Actor: "Customer", BC: "loans", Kind: choreo.KindCommand, Name: "CancelLoan", Outcome: choreo.OutcomeSucceeded},
			},
			wantOK: true,
		},
		{
			name: "bare_succeeded_with_external_noop",
			specSrc: `context loans {
  event LoanCanceled v1
  command HandleWebhook { emits LoanCanceled }
  external Webhook { dispatches HandleWebhook via "Webhook Inbound ACL" }
}
scenario "mixed" {
  flow loans.HandleWebhook -> succeeded { reaches loans.LoanCanceled }
  flow loans.HandleWebhook from Webhook -> noop
}
`,
			rawNodes: []choreo.RawNode{
				{ID: "ext1", TraceID: "t1", FlowKey: "mixed", Kind: choreo.KindExternal, Name: "Webhook", Outcome: choreo.OutcomeSucceeded},
				{ID: "in1", ParentID: "ext1", TraceID: "t1", FlowKey: "mixed", BC: "loans", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryInboundACL, Name: "Webhook Inbound ACL", External: "Webhook", Outcome: choreo.OutcomeSucceeded},
				{ID: "s1", ParentID: "in1", TraceID: "t1", FlowKey: "mixed", External: "Webhook", BC: "loans", Kind: choreo.KindCommand, Name: "HandleWebhook", Outcome: choreo.OutcomeSucceeded},
				{ID: "e1", ParentID: "s1", TraceID: "t1", FlowKey: "mixed", BC: "loans", Kind: choreo.KindEvent, Name: "LoanCanceled", Outcome: choreo.OutcomeSucceeded, Metadata: map[string]any{"eventVersion": 1}},
				{ID: "ext2", TraceID: "t2", FlowKey: "mixed", Kind: choreo.KindExternal, Name: "Webhook", Outcome: choreo.OutcomeSucceeded},
				{ID: "in2", ParentID: "ext2", TraceID: "t2", FlowKey: "mixed", BC: "loans", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryInboundACL, Name: "Webhook Inbound ACL", External: "Webhook", Outcome: choreo.OutcomeSucceeded},
				{ID: "n1", ParentID: "in2", TraceID: "t2", FlowKey: "mixed", External: "Webhook", BC: "loans", Kind: choreo.KindCommand, Name: "HandleWebhook", Outcome: choreo.OutcomeSucceeded},
			},
			wantOK: true,
		},
		{
			name: "different_actor_succeeded_does_not_excuse_noop_event",
			specSrc: `context loans {
  event LoanCanceled v1
  command CancelLoan { emits LoanCanceled }
  actor Customer { dispatches CancelLoan }
  actor Admin { dispatches CancelLoan }
}
scenario "mixed" {
  flow loans.CancelLoan by Admin -> succeeded { reaches loans.LoanCanceled }
  flow loans.CancelLoan by Customer -> noop
}
`,
			rawNodes: []choreo.RawNode{
				{ID: "s1", TraceID: "t1", FlowKey: "mixed", Actor: "Admin", BC: "loans", Kind: choreo.KindCommand, Name: "CancelLoan", Outcome: choreo.OutcomeSucceeded},
				{ID: "e1", ParentID: "s1", TraceID: "t1", FlowKey: "mixed", BC: "loans", Kind: choreo.KindEvent, Name: "LoanCanceled", Outcome: choreo.OutcomeSucceeded},
				{ID: "n1", TraceID: "t2", FlowKey: "mixed", Actor: "Customer", BC: "loans", Kind: choreo.KindCommand, Name: "CancelLoan", Outcome: choreo.OutcomeSucceeded},
				{ID: "e2", ParentID: "n1", TraceID: "t2", FlowKey: "mixed", BC: "loans", Kind: choreo.KindEvent, Name: "LoanCanceled", Outcome: choreo.OutcomeSucceeded},
			},
			wantOK: false,
		},
		{
			name: "external_succeeded_does_not_excuse_actor_noop_event",
			specSrc: `context loans {
  event LoanCanceled v1
  command CancelLoan { emits LoanCanceled }
  actor Customer { dispatches CancelLoan }
  external Webhook { dispatches CancelLoan via "Webhook Inbound ACL" }
}
scenario "mixed" {
  flow loans.CancelLoan from Webhook -> succeeded { reaches loans.LoanCanceled }
  flow loans.CancelLoan by Customer -> noop
}
`,
			rawNodes: []choreo.RawNode{
				{ID: "ext1", TraceID: "t1", FlowKey: "mixed", Kind: choreo.KindExternal, Name: "Webhook", Outcome: choreo.OutcomeSucceeded},
				{ID: "in1", ParentID: "ext1", TraceID: "t1", FlowKey: "mixed", BC: "loans", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryInboundACL, Name: "Webhook Inbound ACL", External: "Webhook", Outcome: choreo.OutcomeSucceeded},
				{ID: "s1", ParentID: "in1", TraceID: "t1", FlowKey: "mixed", External: "Webhook", BC: "loans", Kind: choreo.KindCommand, Name: "CancelLoan", Outcome: choreo.OutcomeSucceeded},
				{ID: "e1", ParentID: "s1", TraceID: "t1", FlowKey: "mixed", BC: "loans", Kind: choreo.KindEvent, Name: "LoanCanceled", Outcome: choreo.OutcomeSucceeded},
				{ID: "n1", TraceID: "t2", FlowKey: "mixed", Actor: "Customer", BC: "loans", Kind: choreo.KindCommand, Name: "CancelLoan", Outcome: choreo.OutcomeSucceeded},
				{ID: "e2", ParentID: "n1", TraceID: "t2", FlowKey: "mixed", BC: "loans", Kind: choreo.KindEvent, Name: "LoanCanceled", Outcome: choreo.OutcomeSucceeded},
			},
			wantOK: false,
		},
		{
			name: "actor_and_bare_noop_count_independently",
			specSrc: `context loans {
  event LoanCanceled v1
  command CancelLoan { emits LoanCanceled }
  actor Customer { dispatches CancelLoan }
  actor Admin { dispatches CancelLoan }
}
scenario "mixed" {
  flow loans.CancelLoan by Customer -> noop
  flow loans.CancelLoan -> noop
}
`,
			rawNodes: []choreo.RawNode{
				{ID: "n1", TraceID: "t1", FlowKey: "mixed", Actor: "Customer", BC: "loans", Kind: choreo.KindCommand, Name: "CancelLoan", Outcome: choreo.OutcomeSucceeded},
				{ID: "n2", TraceID: "t2", FlowKey: "mixed", Actor: "Admin", BC: "loans", Kind: choreo.KindCommand, Name: "CancelLoan", Outcome: choreo.OutcomeSucceeded},
			},
			wantOK: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f, diags := spec.ParseFile("noop_sibling.choreo", []byte(tc.specSrc))
			if len(diags) > 0 {
				t.Fatalf("unexpected parse diagnostics: %+v", diags)
			}
			ws := spec.MergeFiles("", f)
			snap, err := choreo.Canonicalize(tc.rawNodes)
			if err != nil {
				t.Fatalf("Canonicalize: %v", err)
			}
			rep, err := spec.Verify(ws, snap, spec.VerifyConfig{AllowUnexercised: true})
			if err != nil {
				t.Fatalf("Verify: %v", err)
			}
			if rep.OK != tc.wantOK {
				t.Fatalf("Verify OK=%t, want %t; mismatches=%+v", rep.OK, tc.wantOK, rep.Mismatches)
			}
		})
	}
}
