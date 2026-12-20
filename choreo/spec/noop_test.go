package spec_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/choreo/spec"
)

func TestNoop_ParseFormatCompileAndVerify(t *testing.T) {
	t.Parallel()

	src := `actor Clerk
external Webhook

context loans {
  event LoanCanceled v1

  command CancelLoan public by Clerk {
    rejects "not found", "already closed"
    emits LoanCanceled
  }

  command HandleWebhook public from Webhook via "Webhook Inbound ACL" {
    emits LoanCanceled
  }
}

scenario "cancel-happy" {
  flow loans.CancelLoan by Clerk -> succeeded {
    reaches loans.LoanCanceled
  }
}

scenario "webhook-happy" {
  flow loans.HandleWebhook from Webhook -> succeeded {
    reaches loans.LoanCanceled
  }
}

scenario "cancel-noop" {
  flow loans.CancelLoan by Clerk -> noop
}

scenario "webhook-noop" {
  flow loans.HandleWebhook from Webhook -> noop
}

scenario "cancel-rejected" {
  flow loans.CancelLoan by Clerk -> rejected
}
`

	// Format preserves -> noop.
	formatted, err := spec.FormatSource("noop.choreo", []byte(src))
	if err != nil {
		t.Fatalf("FormatSource: %v", err)
	}
	if !strings.Contains(string(formatted), "flow loans.CancelLoan by Clerk -> noop") ||
		!strings.Contains(string(formatted), "flow loans.HandleWebhook from Webhook -> noop") {
		t.Fatalf("FormatSource dropped -> noop:\n%s", formatted)
	}

	dir := t.TempDir()
	if wErr := os.WriteFile(filepath.Join(dir, "noop.choreo"), formatted, 0o600); wErr != nil {
		t.Fatalf("write spec: %v", wErr)
	}
	ws, diags, err := spec.LoadPath(dir)
	if err != nil || len(diags) > 0 {
		t.Fatalf("LoadPath: err=%v diags=%+v", err, diags)
	}

	compiled, err := spec.CompileSnapshot(ws)
	if err != nil {
		t.Fatalf("CompileSnapshot: %v", err)
	}

	var cancelNoopNodes, webhookNoopNodes, cancelRejectedNodes []choreo.Node
	for _, n := range compiled.Nodes {
		switch n.FlowKey {
		case "cancel-noop":
			cancelNoopNodes = append(cancelNoopNodes, n)
		case "webhook-noop":
			webhookNoopNodes = append(webhookNoopNodes, n)
		case "cancel-rejected":
			cancelRejectedNodes = append(cancelRejectedNodes, n)
		}
	}

	if len(cancelNoopNodes) != 1 || cancelNoopNodes[0].Outcome != choreo.OutcomeSucceeded {
		t.Fatalf("expected single succeeded command node for cancel-noop, got %+v", cancelNoopNodes)
	}
	if len(webhookNoopNodes) != 3 {
		t.Fatalf("expected external + inbound-acl + command for webhook-noop, got %+v", webhookNoopNodes)
	}
	if len(cancelRejectedNodes) != 1 || cancelRejectedNodes[0].Outcome != choreo.OutcomeRejected || cancelRejectedNodes[0].Error != "" {
		t.Fatalf("expected rejected command with empty error (no Rejects[0] guess), got %+v", cancelRejectedNodes)
	}

	// Verify passes on matching compiled snapshot.
	report, err := spec.Verify(ws, compiled, spec.VerifyConfig{})
	if err != nil {
		t.Fatalf("spec.Verify(compiled): %v", err)
	}
	if !report.OK {
		t.Fatalf("expected spec.Verify to pass on compiled noop snapshot, got %+v", report.Mismatches)
	}

	// Verify fails if a noop live trace emits a domain event.
	violated, err := choreo.Canonicalize([]choreo.RawNode{
		{ID: "c1", TraceID: "t1", FlowKey: "cancel-noop", Actor: "Clerk", BC: "loans", Kind: choreo.KindCommand, Name: "CancelLoan", PublicCommand: true, Outcome: choreo.OutcomeSucceeded},
		{ID: "e1", ParentID: "c1", TraceID: "t1", FlowKey: "cancel-noop", BC: "loans", Kind: choreo.KindEvent, Name: "LoanCanceled", Outcome: choreo.OutcomeSucceeded},
		{ID: "ext", TraceID: "t2", FlowKey: "webhook-noop", Kind: choreo.KindExternal, Name: "Webhook", Outcome: choreo.OutcomeSucceeded},
		{ID: "in", ParentID: "ext", TraceID: "t2", FlowKey: "webhook-noop", BC: "loans", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryInboundACL, Name: "Webhook Inbound ACL", External: "Webhook", Outcome: choreo.OutcomeSucceeded},
		{ID: "c2", ParentID: "in", TraceID: "t2", FlowKey: "webhook-noop", External: "Webhook", BC: "loans", Kind: choreo.KindCommand, Name: "HandleWebhook", PublicCommand: true, Outcome: choreo.OutcomeSucceeded},
		{ID: "c3", TraceID: "t3", FlowKey: "cancel-rejected", Actor: "Clerk", BC: "loans", Kind: choreo.KindCommand, Name: "CancelLoan", PublicCommand: true, Outcome: choreo.OutcomeRejected},
	})
	if err != nil {
		t.Fatalf("Canonicalize violated: %v", err)
	}
	badReport, err := spec.Verify(ws, violated, spec.VerifyConfig{})
	if err != nil {
		t.Fatalf("spec.Verify(violated): %v", err)
	}
	if badReport.OK {
		t.Fatal("expected spec.Verify to fail when noop flow emitted LoanCanceled")
	}
	var sawNoopMismatch bool
	for _, mm := range badReport.Mismatches {
		if strings.Contains(mm.Detail, "noop flow emitted") {
			sawNoopMismatch = true
			break
		}
	}
	if !sawNoopMismatch {
		t.Fatalf("expected noop flow mismatch detail, got %+v", badReport.Mismatches)
	}
}
