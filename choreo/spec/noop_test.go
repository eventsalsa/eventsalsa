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

	// Matrix of every violating node kind, direct outbound external call, mixed clean+violating traces, and wrong outcome.
	matrix := []struct {
		name   string
		extra  []choreo.RawNode
		cancel choreo.Outcome
	}{
		{name: "wrong outcome rejected", cancel: choreo.OutcomeRejected},
		{name: "emits projection", cancel: choreo.OutcomeSucceeded, extra: []choreo.RawNode{{ID: "x", ParentID: "c1", TraceID: "t1", FlowKey: "cancel-noop", BC: "loans", Kind: choreo.KindProjection, Name: "views", Outcome: choreo.OutcomeSucceeded}}},
		{name: "emits policy", cancel: choreo.OutcomeSucceeded, extra: []choreo.RawNode{{ID: "x", ParentID: "c1", TraceID: "t1", FlowKey: "cancel-noop", BC: "loans", Kind: choreo.KindPolicy, Name: "P", Outcome: choreo.OutcomeSucceeded}}},
		{name: "emits outbound acl", cancel: choreo.OutcomeSucceeded, extra: []choreo.RawNode{{ID: "x", ParentID: "c1", TraceID: "t1", FlowKey: "cancel-noop", BC: "loans", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryOutboundACL, Name: "Out", Contract: "loans.c.v1", Outcome: choreo.OutcomeSucceeded}}},
		{name: "emits integration event", cancel: choreo.OutcomeSucceeded, extra: []choreo.RawNode{{ID: "x", ParentID: "c1", TraceID: "t1", FlowKey: "cancel-noop", BC: "loans", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryIntegrationEvent, Name: "Ev", Contract: "loans.c.v1", Outcome: choreo.OutcomeSucceeded}}},
		{name: "emits child command", cancel: choreo.OutcomeSucceeded, extra: []choreo.RawNode{{ID: "x", ParentID: "c1", TraceID: "t1", FlowKey: "cancel-noop", BC: "loans", Kind: choreo.KindCommand, Name: "Inner", Outcome: choreo.OutcomeSucceeded}}},
		{name: "direct outbound external call", cancel: choreo.OutcomeSucceeded, extra: []choreo.RawNode{{ID: "x", ParentID: "c1", TraceID: "t1", FlowKey: "cancel-noop", Kind: choreo.KindExternal, Name: "Webhook", Outcome: choreo.OutcomeSucceeded}}},
		{name: "second trace under same flowKey violates", cancel: choreo.OutcomeSucceeded, extra: []choreo.RawNode{
			{ID: "c1b", TraceID: "t1b", FlowKey: "cancel-noop", Actor: "Clerk", BC: "loans", Kind: choreo.KindCommand, Name: "CancelLoan", PublicCommand: true, Outcome: choreo.OutcomeSucceeded},
			{ID: "e1b", ParentID: "c1b", TraceID: "t1b", FlowKey: "cancel-noop", BC: "loans", Kind: choreo.KindEvent, Name: "LoanCanceled", Outcome: choreo.OutcomeSucceeded},
		}},
	}
	for _, tc := range matrix {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			nodes := []choreo.RawNode{
				{ID: "c1", TraceID: "t1", FlowKey: "cancel-noop", Actor: "Clerk", BC: "loans", Kind: choreo.KindCommand, Name: "CancelLoan", PublicCommand: true, Outcome: tc.cancel},
				{ID: "ext", TraceID: "t2", FlowKey: "webhook-noop", Kind: choreo.KindExternal, Name: "Webhook", Outcome: choreo.OutcomeSucceeded},
				{ID: "in", ParentID: "ext", TraceID: "t2", FlowKey: "webhook-noop", BC: "loans", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryInboundACL, Name: "Webhook Inbound ACL", External: "Webhook", Outcome: choreo.OutcomeSucceeded},
				{ID: "c2", ParentID: "in", TraceID: "t2", FlowKey: "webhook-noop", External: "Webhook", BC: "loans", Kind: choreo.KindCommand, Name: "HandleWebhook", PublicCommand: true, Outcome: choreo.OutcomeSucceeded},
				{ID: "c3", TraceID: "t3", FlowKey: "cancel-rejected", Actor: "Clerk", BC: "loans", Kind: choreo.KindCommand, Name: "CancelLoan", PublicCommand: true, Outcome: choreo.OutcomeRejected},
			}
			nodes = append(nodes, tc.extra...)
			snap, cErr := choreo.Canonicalize(nodes)
			if cErr != nil {
				t.Fatalf("Canonicalize: %v", cErr)
			}
			rep, vErr := spec.Verify(ws, snap, spec.VerifyConfig{AllowUnexercised: true})
			if vErr != nil {
				t.Fatalf("spec.Verify: %v", vErr)
			}
			if rep.OK {
				t.Fatalf("expected spec.Verify to fail for %s", tc.name)
			}
		})
	}
}

func TestNoop_InvalidOutcomeContextOnlyAndEmptyFlowKey(t *testing.T) {
	t.Parallel()

	// Invalid outcome reports expected diagnostic wording.
	_, diags := spec.ParseFile("bad_outcome.choreo", []byte(`
actor Clerk
context loans { command Cancel public by Clerk {} }
scenario "bad" { flow loans.Cancel by Clerk -> bogus }
`))
	var sawMsg bool
	for _, d := range diags {
		if strings.Contains(d.Message, "succeeded, noop, or rejected") {
			sawMsg = true
		}
	}
	if !sawMsg {
		t.Fatalf("expected outcome diagnostic listing succeeded, noop, or rejected, got %+v", diags)
	}

	// Context-only spec (zero scenarios) still synthesizes full topology.
	dirOnly := t.TempDir()
	if wErr := os.WriteFile(filepath.Join(dirOnly, "ctx.choreo"), []byte(`
actor Clerk
context loans {
  event LoanCanceled v1
  command CancelLoan public by Clerk { emits LoanCanceled }
}
`), 0o600); wErr != nil {
		t.Fatalf("write ctx spec: %v", wErr)
	}
	wsOnly, pDiags, err := spec.LoadPath(dirOnly)
	if err != nil || len(pDiags) > 0 {
		t.Fatalf("LoadPath ctx-only: err=%v diags=%+v", err, pDiags)
	}
	snapOnly, err := spec.CompileSnapshot(wsOnly)
	if err != nil {
		t.Fatalf("CompileSnapshot ctx-only: %v", err)
	}
	if len(snapOnly.Nodes) != 2 {
		t.Fatalf("expected synthesized command + event nodes, got %+v", snapOnly.Nodes)
	}

	// Declared scenario "" with bare succeeded does not collide with synthesized flows.
	dirEmptyKey := t.TempDir()
	if wErr := os.WriteFile(filepath.Join(dirEmptyKey, "empty_key.choreo"), []byte(`
actor Clerk
context loans {
  event LoanCanceled v1
  command CancelLoan public by Clerk { emits LoanCanceled }
}
scenario "" {
  flow loans.CancelLoan by Clerk -> succeeded
}
`), 0o600); wErr != nil {
		t.Fatalf("write empty_key spec: %v", wErr)
	}
	wsEmpty, pDiags, err := spec.LoadPath(dirEmptyKey)
	if err != nil || len(pDiags) > 0 {
		t.Fatalf("LoadPath empty key: err=%v diags=%+v", err, pDiags)
	}
	snapEmpty, err := spec.CompileSnapshot(wsEmpty)
	if err != nil {
		t.Fatalf("CompileSnapshot empty key: %v", err)
	}
	if len(snapEmpty.Nodes) != 1 {
		t.Fatalf("declared scenario \"\" without targets must emit only command node, got %+v", snapEmpty.Nodes)
	}
}

func TestNoop_SiblingSucceededAndNoopInSameScenario(t *testing.T) {
	t.Parallel()

	src := `actor Clerk
external Webhook

context loans {
  event CopyReturned v1

  command ReturnCopy public by Clerk {
    emits CopyReturned
  }

  command HandleWebhook public from Webhook via "Webhook Inbound ACL" {
    emits CopyReturned
  }
}

scenario "duplicate-return-noop" {
  flow loans.ReturnCopy by Clerk -> succeeded {
    reaches loans.CopyReturned
  }
  flow loans.ReturnCopy by Clerk -> noop
}

scenario "duplicate-webhook-noop" {
  flow loans.HandleWebhook from Webhook -> succeeded {
    reaches loans.CopyReturned
  }
  flow loans.HandleWebhook from Webhook -> noop
}
`
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "sibling.choreo"), []byte(src), 0o600); err != nil {
		t.Fatalf("write spec: %v", err)
	}
	ws, diags, err := spec.LoadPath(dir)
	if err != nil || len(diags) > 0 {
		t.Fatalf("LoadPath: err=%v diags=%+v", err, diags)
	}

	// Verify spec.CompileSnapshot passes against itself when succeeded and noop share a scenario.
	compiled, err := spec.CompileSnapshot(ws)
	if err != nil {
		t.Fatalf("CompileSnapshot: %v", err)
	}
	selfReport, err := spec.Verify(ws, compiled, spec.VerifyConfig{})
	if err != nil {
		t.Fatalf("Verify(compiled): %v", err)
	}
	if !selfReport.OK {
		t.Fatalf("expected spec.Verify to pass on compiled sibling noop snapshot, got %+v", selfReport.Mismatches)
	}

	// Live snapshot with 1 succeeded + 1 noop for both actor command and external webhook passes.
	livePass := []choreo.RawNode{
		{ID: "c1", TraceID: "t1", FlowKey: "duplicate-return-noop", Actor: "Clerk", BC: "loans", Kind: choreo.KindCommand, Name: "ReturnCopy", PublicCommand: true, Outcome: choreo.OutcomeSucceeded},
		{ID: "e1", ParentID: "c1", TraceID: "t1", FlowKey: "duplicate-return-noop", BC: "loans", Kind: choreo.KindEvent, Name: "CopyReturned", Outcome: choreo.OutcomeSucceeded},
		{ID: "c2", TraceID: "t2", FlowKey: "duplicate-return-noop", Actor: "Clerk", BC: "loans", Kind: choreo.KindCommand, Name: "ReturnCopy", PublicCommand: true, Outcome: choreo.OutcomeSucceeded},
		{ID: "ext1", TraceID: "t3", FlowKey: "duplicate-webhook-noop", Kind: choreo.KindExternal, Name: "Webhook", Outcome: choreo.OutcomeSucceeded},
		{ID: "in1", ParentID: "ext1", TraceID: "t3", FlowKey: "duplicate-webhook-noop", BC: "loans", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryInboundACL, Name: "Webhook Inbound ACL", External: "Webhook", Outcome: choreo.OutcomeSucceeded},
		{ID: "w1", ParentID: "in1", TraceID: "t3", FlowKey: "duplicate-webhook-noop", External: "Webhook", BC: "loans", Kind: choreo.KindCommand, Name: "HandleWebhook", PublicCommand: true, Outcome: choreo.OutcomeSucceeded},
		{ID: "we1", ParentID: "w1", TraceID: "t3", FlowKey: "duplicate-webhook-noop", BC: "loans", Kind: choreo.KindEvent, Name: "CopyReturned", Outcome: choreo.OutcomeSucceeded},
		{ID: "ext2", TraceID: "t4", FlowKey: "duplicate-webhook-noop", Kind: choreo.KindExternal, Name: "Webhook", Outcome: choreo.OutcomeSucceeded},
		{ID: "in2", ParentID: "ext2", TraceID: "t4", FlowKey: "duplicate-webhook-noop", BC: "loans", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryInboundACL, Name: "Webhook Inbound ACL", External: "Webhook", Outcome: choreo.OutcomeSucceeded},
		{ID: "w2", ParentID: "in2", TraceID: "t4", FlowKey: "duplicate-webhook-noop", External: "Webhook", BC: "loans", Kind: choreo.KindCommand, Name: "HandleWebhook", PublicCommand: true, Outcome: choreo.OutcomeSucceeded},
	}
	passSnap, err := choreo.Canonicalize(livePass)
	if err != nil {
		t.Fatalf("Canonicalize livePass: %v", err)
	}
	passReport, err := spec.Verify(ws, passSnap, spec.VerifyConfig{})
	if err != nil {
		t.Fatalf("Verify(livePass): %v", err)
	}
	if !passReport.OK {
		t.Fatalf("expected live sibling succeeded+noop to pass, got %+v", passReport.Mismatches)
	}

	// 1 succeeded + 0 noop fails.
	missingNoopSnap, err := choreo.Canonicalize(livePass[:2])
	if err != nil {
		t.Fatalf("Canonicalize missingNoop: %v", err)
	}
	missingNoopRep, err := spec.Verify(ws, missingNoopSnap, spec.VerifyConfig{AllowUnexercised: true})
	if err != nil {
		t.Fatalf("Verify(missingNoop): %v", err)
	}
	if missingNoopRep.OK {
		t.Fatal("expected Verify to fail when 1 succeeded + 0 noop traces exist")
	}

	// 2 noop declared + only 1 clean noop + 1 violating fails.
	twoNoopSrc := `actor Clerk
context loans {
  event CopyReturned v1
  command ReturnCopy public by Clerk { emits CopyReturned }
}
scenario "two-noop" {
  flow loans.ReturnCopy by Clerk -> noop
  flow loans.ReturnCopy by Clerk -> noop
}
`
	twoNoopDir := t.TempDir()
	if wErr := os.WriteFile(filepath.Join(twoNoopDir, "two_noop.choreo"), []byte(twoNoopSrc), 0o600); wErr != nil {
		t.Fatalf("write two_noop spec: %v", wErr)
	}
	twoNoopWS, twoNoopDiags, err := spec.LoadPath(twoNoopDir)
	if err != nil || len(twoNoopDiags) > 0 {
		t.Fatalf("LoadPath two_noop: err=%v diags=%+v", err, twoNoopDiags)
	}
	twoNoopSnap, err := choreo.Canonicalize([]choreo.RawNode{
		{ID: "n1", TraceID: "t1", FlowKey: "two-noop", Actor: "Clerk", BC: "loans", Kind: choreo.KindCommand, Name: "ReturnCopy", PublicCommand: true, Outcome: choreo.OutcomeSucceeded},
		{ID: "n2", TraceID: "t2", FlowKey: "two-noop", Actor: "Clerk", BC: "loans", Kind: choreo.KindCommand, Name: "ReturnCopy", PublicCommand: true, Outcome: choreo.OutcomeSucceeded},
		{ID: "e2", ParentID: "n2", TraceID: "t2", FlowKey: "two-noop", BC: "loans", Kind: choreo.KindEvent, Name: "CopyReturned", Outcome: choreo.OutcomeSucceeded},
	})
	if err != nil {
		t.Fatalf("Canonicalize twoNoop: %v", err)
	}
	twoNoopRep, err := spec.Verify(twoNoopWS, twoNoopSnap, spec.VerifyConfig{AllowUnexercised: true})
	if err != nil {
		t.Fatalf("Verify(twoNoop): %v", err)
	}
	if twoNoopRep.OK {
		t.Fatal("expected Verify to fail when 2 noop declared but only 1 clean noop + 1 violating exist")
	}

	// 1 noop alone with event fails.
	oneNoopSrc := `actor Clerk
context loans {
  event CopyReturned v1
  command ReturnCopy public by Clerk { emits CopyReturned }
}
scenario "one-noop" {
  flow loans.ReturnCopy by Clerk -> noop
}
`
	oneNoopDir := t.TempDir()
	if wErr := os.WriteFile(filepath.Join(oneNoopDir, "one_noop.choreo"), []byte(oneNoopSrc), 0o600); wErr != nil {
		t.Fatalf("write one_noop spec: %v", wErr)
	}
	oneNoopWS, oneNoopDiags, err := spec.LoadPath(oneNoopDir)
	if err != nil || len(oneNoopDiags) > 0 {
		t.Fatalf("LoadPath one_noop: err=%v diags=%+v", err, oneNoopDiags)
	}
	oneNoopSnap, err := choreo.Canonicalize([]choreo.RawNode{
		{ID: "n1", TraceID: "t1", FlowKey: "one-noop", Actor: "Clerk", BC: "loans", Kind: choreo.KindCommand, Name: "ReturnCopy", PublicCommand: true, Outcome: choreo.OutcomeSucceeded},
		{ID: "e1", ParentID: "n1", TraceID: "t1", FlowKey: "one-noop", BC: "loans", Kind: choreo.KindEvent, Name: "CopyReturned", Outcome: choreo.OutcomeSucceeded},
	})
	if err != nil {
		t.Fatalf("Canonicalize oneNoop: %v", err)
	}
	oneNoopRep, err := spec.Verify(oneNoopWS, oneNoopSnap, spec.VerifyConfig{AllowUnexercised: true})
	if err != nil {
		t.Fatalf("Verify(oneNoop): %v", err)
	}
	if oneNoopRep.OK {
		t.Fatal("expected Verify to fail when 1 noop alone emits an event")
	}

	// 1 succeeded + 2 noop declared with only 1 succeeded + 1 clean noop fails with count mismatch.
	mixedShortSrc := `actor Clerk
context loans {
  event CopyReturned v1
  command ReturnCopy public by Clerk { emits CopyReturned }
}
scenario "mixed-short" {
  flow loans.ReturnCopy by Clerk -> succeeded { reaches loans.CopyReturned }
  flow loans.ReturnCopy by Clerk -> noop
  flow loans.ReturnCopy by Clerk -> noop
}
`
	mixedShortDir := t.TempDir()
	if wErr := os.WriteFile(filepath.Join(mixedShortDir, "mixed_short.choreo"), []byte(mixedShortSrc), 0o600); wErr != nil {
		t.Fatalf("write mixed_short spec: %v", wErr)
	}
	mixedShortWS, msDiags, err := spec.LoadPath(mixedShortDir)
	if err != nil || len(msDiags) > 0 {
		t.Fatalf("LoadPath mixed_short: err=%v diags=%+v", err, msDiags)
	}
	mixedShortSnap, err := choreo.Canonicalize([]choreo.RawNode{
		{ID: "s1", TraceID: "t1", FlowKey: "mixed-short", Actor: "Clerk", BC: "loans", Kind: choreo.KindCommand, Name: "ReturnCopy", PublicCommand: true, Outcome: choreo.OutcomeSucceeded},
		{ID: "e1", ParentID: "s1", TraceID: "t1", FlowKey: "mixed-short", BC: "loans", Kind: choreo.KindEvent, Name: "CopyReturned", Outcome: choreo.OutcomeSucceeded},
		{ID: "n1", TraceID: "t2", FlowKey: "mixed-short", Actor: "Clerk", BC: "loans", Kind: choreo.KindCommand, Name: "ReturnCopy", PublicCommand: true, Outcome: choreo.OutcomeSucceeded},
	})
	if err != nil {
		t.Fatalf("Canonicalize mixedShort: %v", err)
	}
	msRep, err := spec.Verify(mixedShortWS, mixedShortSnap, spec.VerifyConfig{AllowUnexercised: true})
	if err != nil {
		t.Fatalf("Verify(mixedShort): %v", err)
	}
	if msRep.OK {
		t.Fatal("expected Verify to fail when 1 succeeded + 2 noop declared but only 1 clean noop exists")
	}
	var sawCountMsg bool
	for _, mm := range msRep.Mismatches {
		if strings.Contains(mm.Detail, "expected 2 clean noop trace(s), found 1") {
			sawCountMsg = true
			break
		}
	}
	if !sawCountMsg {
		t.Fatalf("expected clean noop count detail, got %+v", msRep.Mismatches)
	}

	// Only 1 clean noop (missing succeeded event) fails succeeded flow's reaches assertion.
	onlyNoopSnap, err := choreo.Canonicalize(livePass[2:3])
	if err != nil {
		t.Fatalf("Canonicalize onlyNoop: %v", err)
	}
	onlyNoopRep, err := spec.Verify(ws, onlyNoopSnap, spec.VerifyConfig{AllowUnexercised: true})
	if err != nil {
		t.Fatalf("Verify(onlyNoop): %v", err)
	}
	if onlyNoopRep.OK {
		t.Fatal("expected Verify to fail when only noop ran without required succeeded reaches event")
	}
}
