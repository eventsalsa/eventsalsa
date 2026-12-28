package spec_test

import (
	"strings"
	"testing"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/choreo/diff"
	"eventsalsa.dev/choreo/spec"
)

func TestPublishWhen_ParseFormatRoundTripAndContextualKeyword(t *testing.T) {
	t.Parallel()

	src := `context ledger {
  contract ledger.integration.journal_entry_posted.v1
  contract ledger.integration.journal_entry_posted.v2
  event JournalEntryPosted v1
  command PostJournalEntry {
    emits JournalEntryPosted
  }
  actor when {
    dispatches PostJournalEntry
  }

  on JournalEntryPosted {
    publishes ledger.integration.journal_entry_posted.v1 via "JournalEntryPosted Outbound ACL" when "  entry_type != reversal  "
    publishes ledger.integration.journal_entry_posted.v2 via "JournalEntryPosted v2 Outbound ACL"
  }
}

scenario "manual-entry" {
  step ledger.PostJournalEntry by when {
    ledger.JournalEntryPosted when "  entry_type != reversal  "
  }
}
`
	f, diags := spec.ParseFile("publish_when.choreo", []byte(src))
	if len(diags) > 0 {
		t.Fatalf("unexpected parse diagnostics: %+v", diags)
	}
	pubs := f.Contexts[0].Reactions[0].Publishes
	if len(pubs) != 2 {
		t.Fatalf("expected 2 publish rules, got %d", len(pubs))
	}
	if pubs[0].When != "entry_type != reversal" {
		t.Fatalf("expected trimmed guard 'entry_type != reversal', got %q", pubs[0].When)
	}
	if pubs[1].When != "" {
		t.Fatalf("expected empty guard on unguarded publish, got %q", pubs[1].When)
	}
	if f.Contexts[0].Actors[0].Name != "when" {
		t.Fatalf("expected contextual identifier 'when' as actor name, got %q", f.Contexts[0].Actors[0].Name)
	}

	formatted := string(spec.FormatFile(f))
	for _, want := range []string{
		`actor when {`,
		`publishes ledger.integration.journal_entry_posted.v1 via "JournalEntryPosted Outbound ACL" when "entry_type != reversal"`,
		`publishes ledger.integration.journal_entry_posted.v2 via "JournalEntryPosted v2 Outbound ACL"`,
		`ledger.JournalEntryPosted when "entry_type != reversal"`,
	} {
		if !strings.Contains(formatted, want) {
			t.Fatalf("formatted output missing %q:\n%s", want, formatted)
		}
	}

	f2, diags2 := spec.ParseFile("publish_when.choreo", []byte(formatted))
	if len(diags2) > 0 {
		t.Fatalf("round-trip parse diagnostics: %+v", diags2)
	}
	if formatted2 := string(spec.FormatFile(f2)); formatted2 != formatted {
		t.Fatalf("format not idempotent:\n---first---\n%s\n---second---\n%s", formatted, formatted2)
	}
}

func TestPublishWhen_ParseErrors(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		stmt string
		want string
	}{
		{
			name: "empty publish guard",
			stmt: `publishes ledger.integration.x.v1 via "ACL" when ""`,
			want: "must not be empty",
		},
		{
			name: "whitespace publish guard",
			stmt: `publishes ledger.integration.x.v1 via "ACL" when "  \t "`,
			want: "must not be empty",
		},
		{
			name: "missing publish guard string",
			stmt: `publishes ledger.integration.x.v1 via "ACL" when {}`,
			want: "expected string publish guard condition",
		},
		{
			name: "missing publish guard identifier",
			stmt: `publishes ledger.integration.x.v1 via "ACL" when reversal`,
			want: "expected string publish guard condition",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			src := `context ledger {
  on JournalEntryPosted {
    ` + tc.stmt + `
  }
}`
			_, diags := spec.ParseFile("bad.choreo", []byte(src))
			var matched bool
			for _, d := range diags {
				if d.Code == "CHOREO001" && strings.Contains(d.Message, tc.want) {
					matched = true
				}
			}
			if !matched {
				t.Fatalf("expected CHOREO001 containing %q, got %+v", tc.want, diags)
			}
		})
	}
}

func TestPublishWhen_CompilationAndSynthesizedPreview(t *testing.T) {
	t.Parallel()

	src := `context ledger {
  actor Accountant
  contract ledger.integration.journal_entry_posted.v1
  contract ledger.integration.journal_entry_posted.v2
  event JournalEntryPosted v1
  command PostJournalEntry {
    emits JournalEntryPosted
  }
  actor Accountant {
    dispatches PostJournalEntry
  }
  on JournalEntryPosted {
    publishes ledger.integration.journal_entry_posted.v1 via "JournalEntryPosted Outbound ACL" when "entry_type != reversal"
    publishes ledger.integration.journal_entry_posted.v2 via "JournalEntryPosted v2 Outbound ACL"
  }
}

scenario "reversal-entry" {
  step ledger.PostJournalEntry by Accountant
}

scenario "manual-entry" {
  step ledger.PostJournalEntry by Accountant {
    ledger.JournalEntryPosted when "entry_type != reversal"
  }
}
`
	ws := loadWorkspaceFromSource(t, "treasury_ledger.choreo", src)

	snap, err := spec.CompileSnapshot(ws)
	if err != nil {
		t.Fatalf("CompileSnapshot: %v", err)
	}

	contractsByFlow := func(s *choreo.Snapshot, flowKey string) map[string]choreo.Node {
		out := make(map[string]choreo.Node)
		for _, n := range s.Nodes {
			if n.FlowKey == flowKey && n.Kind == choreo.KindBoundary && n.BoundaryRole == choreo.BoundaryOutboundACL {
				out[n.Contract] = n
			}
		}
		return out
	}

	// Reversal scenario omits guarded v1 and emits unconditional v2.
	rev := contractsByFlow(snap, "reversal-entry")
	if _, hasV1 := rev["ledger.integration.journal_entry_posted.v1"]; hasV1 {
		t.Fatalf("reversal-entry must suppress guarded v1 publish: %+v", rev)
	}
	v2Node, hasV2 := rev["ledger.integration.journal_entry_posted.v2"]
	if !hasV2 {
		t.Fatalf("reversal-entry missing unguarded v2 publish: %+v", rev)
	}
	if v2Node.Metadata != nil {
		t.Fatalf("expected unguarded publish metadata to be nil, got %+v", v2Node.Metadata)
	}

	// Manual scenario activates guarded v1 alongside unconditional v2.
	manual := contractsByFlow(snap, "manual-entry")
	v1Node, hasV1 := manual["ledger.integration.journal_entry_posted.v1"]
	if !hasV1 || manual["ledger.integration.journal_entry_posted.v2"].ID == "" {
		t.Fatalf("manual-entry must emit both v1 and v2 publishes: %+v", manual)
	}
	if got := v1Node.Metadata["when"]; got != "entry_type != reversal" {
		t.Fatalf("expected guarded outbound ACL metadata[when]='entry_type != reversal', got %v", got)
	}

	// Synthesized preview expands all guarded publishes even without scenario activation.
	noScenariosSrc, _, _ := strings.Cut(src, "scenario ")
	wsNoScenarios := loadWorkspaceFromSource(t, "preview.choreo", noScenariosSrc)
	preview, err := spec.CompilePreviewSnapshot(wsNoScenarios)
	if err != nil {
		t.Fatalf("CompilePreviewSnapshot: %v", err)
	}
	var sawV1, sawV2 bool
	for _, n := range preview.Nodes {
		if n.Kind == choreo.KindBoundary && n.BoundaryRole == choreo.BoundaryIntegrationEvent {
			switch n.Contract {
			case "ledger.integration.journal_entry_posted.v1":
				sawV1 = true
			case "ledger.integration.journal_entry_posted.v2":
				sawV2 = true
			}
		}
	}
	if !sawV1 || !sawV2 {
		t.Fatalf("expected CompilePreviewSnapshot to expand both v1 and v2 (v1=%t v2=%t)", sawV1, sawV2)
	}
}

func TestPublishWhen_CompileErrorsAndCollisionHandling(t *testing.T) {
	t.Parallel()

	baseCtx := `context ledger {
  actor Accountant
  contract ledger.integration.a.v1
  contract ledger.integration.b.v1
  event EntryPosted v1
  event OtherEvent v1
  command PostEntry { emits EntryPosted }
  command PostOther { emits OtherEvent }
  actor Accountant { dispatches PostEntry, PostOther }
  on EntryPosted {
    publishes ledger.integration.a.v1 via "A ACL" when "flag A"
    publishes ledger.integration.b.v1 via "B ACL" when "flag B"
  }
}
`
	cases := []struct {
		name     string
		scenario string
		wantErr  string
	}{
		{
			name: "unknown guard",
			scenario: `scenario "s" {
  step ledger.PostEntry by Accountant {
    ledger.EntryPosted when "nope"
  }
}`,
			wantErr: `has no publish rule with guard "nope"`,
		},
		{
			name: "duplicate guard",
			scenario: `scenario "s" {
  step ledger.PostEntry by Accountant {
    ledger.EntryPosted when "flag A"
    ledger.EntryPosted when "flag A"
  }
}`,
			wantErr: `duplicate 'when "flag A"' rule for event ledger.EntryPosted`,
		},
		{
			name: "unused guard",
			scenario: `scenario "s" {
  step ledger.PostOther by Accountant {
    ledger.EntryPosted when "flag A"
  }
}`,
			wantErr: `unused step rule for event ledger.EntryPosted when "flag A"`,
		},
		{
			name: "rejected on event",
			scenario: `scenario "s" {
  step ledger.PostEntry by Accountant {
    ledger.EntryPosted -> rejected
  }
}`,
			wantErr: `event ledger.EntryPosted only supports 'when "..."'`,
		},
		{
			name: "noop on event",
			scenario: `scenario "s" {
  step ledger.PostEntry by Accountant {
    ledger.EntryPosted -> noop
  }
}`,
			wantErr: `event ledger.EntryPosted only supports 'when "..."'`,
		},
		{
			name: "emit on event",
			scenario: `scenario "s" {
  step ledger.PostEntry by Accountant {
    ledger.EntryPosted -> OtherEvent
  }
}`,
			wantErr: `event ledger.EntryPosted only supports 'when "..."'`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ws := loadWorkspaceFromSource(t, "err.choreo", baseCtx+tc.scenario)
			_, err := spec.CompileSnapshot(ws)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("expected error containing %q, got %v", tc.wantErr, err)
			}
		})
	}

	t.Run("same-name policy not shadowed by event", func(t *testing.T) {
		t.Parallel()
		collisionSrc := `context billing {
  actor Clerk
  contract billing.integration.settled.v1
  event Settled v1
  event Audited v1
  command Settle { emits Settled }
  command Audit { emits Audited }
  actor Clerk { dispatches Settle }
  on Settled {
    publishes billing.integration.settled.v1 via "Settled Outbound ACL" when "emit-contract"
  }
  policy Settled {
    on Settled when "audit-flag" {
      dispatches Audit
    }
  }
}

scenario "both" {
  step billing.Settle by Clerk {
    billing.Settled when "audit-flag"
    billing.Settled when "emit-contract"
  }
}

scenario "policy-rejected" {
  step billing.Settle by Clerk {
    billing.Settled -> rejected
    billing.Settled when "audit-flag"
  }
}
`
		ws := loadWorkspaceFromSource(t, "collision.choreo", collisionSrc)
		snap, err := spec.CompileSnapshot(ws)
		if err != nil {
			t.Fatalf("CompileSnapshot collision: %v", err)
		}
		var sawAudit, sawContract, sawPolRej bool
		for _, n := range snap.Nodes {
			if n.FlowKey == "both" && n.Kind == choreo.KindCommand && n.Name == "Audit" {
				sawAudit = true
			}
			if n.FlowKey == "both" && n.Kind == choreo.KindBoundary && n.Contract == "billing.integration.settled.v1" {
				sawContract = true
			}
			if n.FlowKey == "policy-rejected" && n.Kind == choreo.KindPolicy && n.Name == "Settled" && n.Outcome == choreo.OutcomeRejected {
				sawPolRej = true
			}
		}
		if !sawAudit || !sawContract || !sawPolRej {
			t.Fatalf("expected audit=%t contract=%t polRej=%t", sawAudit, sawContract, sawPolRej)
		}
	})
}

func TestPublishWhen_VerifyAndDiffParity(t *testing.T) {
	t.Parallel()

	baseSrc := `context ledger {
  actor Accountant
  contract ledger.integration.journal_entry_posted.v1 {
    name "JournalEntryPosted v1"
  }
  contract ledger.integration.journal_entry_posted.v2 {
    name "JournalEntryPosted v2"
  }
  event JournalEntryPosted v1
  command PostJournalEntry {
    emits JournalEntryPosted
  }
  actor Accountant {
    dispatches PostJournalEntry
  }
  on JournalEntryPosted {
    publishes ledger.integration.journal_entry_posted.v1 via "JournalEntryPosted Outbound ACL" when "entry_type != reversal"
    publishes ledger.integration.journal_entry_posted.v2 via "JournalEntryPosted v2 Outbound ACL"
  }
}

scenario "reversal" {
  step ledger.PostJournalEntry by Accountant
}

scenario "manual" {
  step ledger.PostJournalEntry by Accountant {
    ledger.JournalEntryPosted when "entry_type != reversal"
  }
}
`
	wsBase := loadWorkspaceFromSource(t, "base.choreo", baseSrc)
	specSnap, err := spec.CompileSnapshot(wsBase)
	if err != nil {
		t.Fatalf("CompileSnapshot base: %v", err)
	}

	v1Meta := map[string]any{"eventVersion": 1}
	// Live trace omits metadata["when"] completely.
	traceSnap, err := choreo.Canonicalize([]choreo.RawNode{
		{ID: "r-c1", TraceID: "t1", FlowKey: "reversal", Actor: "Accountant", BC: "ledger", Kind: choreo.KindCommand, Name: "PostJournalEntry", Outcome: choreo.OutcomeSucceeded},
		{ID: "r-e1", ParentID: "r-c1", TraceID: "t1", FlowKey: "reversal", BC: "ledger", Kind: choreo.KindEvent, Name: "JournalEntryPosted", Outcome: choreo.OutcomeSucceeded, Metadata: v1Meta},
		{ID: "r-o2", ParentID: "r-e1", TraceID: "t1", FlowKey: "reversal", BC: "ledger", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryOutboundACL, Name: "JournalEntryPosted v2 Outbound ACL", Contract: "ledger.integration.journal_entry_posted.v2", Outcome: choreo.OutcomeSucceeded},
		{ID: "r-i2", ParentID: "r-o2", TraceID: "t1", FlowKey: "reversal", BC: "ledger", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryIntegrationEvent, Name: "JournalEntryPosted v2", Contract: "ledger.integration.journal_entry_posted.v2", Outcome: choreo.OutcomeSucceeded},

		{ID: "m-c1", TraceID: "t2", FlowKey: "manual", Actor: "Accountant", BC: "ledger", Kind: choreo.KindCommand, Name: "PostJournalEntry", Outcome: choreo.OutcomeSucceeded},
		{ID: "m-e1", ParentID: "m-c1", TraceID: "t2", FlowKey: "manual", BC: "ledger", Kind: choreo.KindEvent, Name: "JournalEntryPosted", Outcome: choreo.OutcomeSucceeded, Metadata: v1Meta},
		{ID: "m-o1", ParentID: "m-e1", TraceID: "t2", FlowKey: "manual", BC: "ledger", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryOutboundACL, Name: "JournalEntryPosted Outbound ACL", Contract: "ledger.integration.journal_entry_posted.v1", Outcome: choreo.OutcomeSucceeded},
		{ID: "m-i1", ParentID: "m-o1", TraceID: "t2", FlowKey: "manual", BC: "ledger", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryIntegrationEvent, Name: "JournalEntryPosted v1", Contract: "ledger.integration.journal_entry_posted.v1", Outcome: choreo.OutcomeSucceeded},
		{ID: "m-o2", ParentID: "m-e1", TraceID: "t2", FlowKey: "manual", BC: "ledger", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryOutboundACL, Name: "JournalEntryPosted v2 Outbound ACL", Contract: "ledger.integration.journal_entry_posted.v2", Outcome: choreo.OutcomeSucceeded},
		{ID: "m-i2", ParentID: "m-o2", TraceID: "t2", FlowKey: "manual", BC: "ledger", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryIntegrationEvent, Name: "JournalEntryPosted v2", Contract: "ledger.integration.journal_entry_posted.v2", Outcome: choreo.OutcomeSucceeded},
	})
	if err != nil {
		t.Fatalf("Canonicalize trace: %v", err)
	}

	report, err := spec.Verify(wsBase, traceSnap, spec.VerifyConfig{})
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if !report.OK {
		t.Fatalf("expected Verify to pass when trace omits metadata[when], got %+v", report.Mismatches)
	}

	structDiff, err := diff.Compare(specSnap, traceSnap, diff.WithStructural())
	if err != nil {
		t.Fatalf("diff structural: %v", err)
	}
	if structDiff.Summary.AddedNodes != 0 || structDiff.Summary.RemovedNodes != 0 || structDiff.Summary.ChangedNodes != 0 {
		t.Fatalf("expected structural diff +0/-0/~0, got %+v", structDiff.Summary)
	}

	t.Run("reversal_only_trace_omits_guarded_v1_without_missing_contract", func(t *testing.T) {
		t.Parallel()
		revOnlySrc := strings.Replace(baseSrc, "\nscenario \"manual\" {\n  step ledger.PostJournalEntry by Accountant {\n    ledger.JournalEntryPosted when \"entry_type != reversal\"\n  }\n}\n", "\n", 1)
		wsRev := loadWorkspaceFromSource(t, "rev_only.choreo", revOnlySrc)
		revTrace, cErr := choreo.Canonicalize([]choreo.RawNode{
			{ID: "r-c1", TraceID: "t1", FlowKey: "reversal", Actor: "Accountant", BC: "ledger", Kind: choreo.KindCommand, Name: "PostJournalEntry", Outcome: choreo.OutcomeSucceeded},
			{ID: "r-e1", ParentID: "r-c1", TraceID: "t1", FlowKey: "reversal", BC: "ledger", Kind: choreo.KindEvent, Name: "JournalEntryPosted", Outcome: choreo.OutcomeSucceeded, Metadata: v1Meta},
			{ID: "r-o2", ParentID: "r-e1", TraceID: "t1", FlowKey: "reversal", BC: "ledger", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryOutboundACL, Name: "JournalEntryPosted v2 Outbound ACL", Contract: "ledger.integration.journal_entry_posted.v2", Outcome: choreo.OutcomeSucceeded},
			{ID: "r-i2", ParentID: "r-o2", TraceID: "t1", FlowKey: "reversal", BC: "ledger", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryIntegrationEvent, Name: "JournalEntryPosted v2", Contract: "ledger.integration.journal_entry_posted.v2", Outcome: choreo.OutcomeSucceeded},
		})
		if cErr != nil {
			t.Fatalf("Canonicalize revTrace: %v", cErr)
		}
		rep, vErr := spec.Verify(wsRev, revTrace, spec.VerifyConfig{})
		if vErr != nil {
			t.Fatalf("Verify revOnly: %v", vErr)
		}
		if !rep.OK {
			t.Fatalf("expected rev-only Verify to pass with guarded v1 omitted, got %+v", rep.Mismatches)
		}
	})

	t.Run("unguarded_publish_after_guarded_still_required", func(t *testing.T) {
		t.Parallel()
		mixedSrc := `context ledger {
  actor Accountant
  contract ledger.integration.c.v1
  event A v1
  event B v1
  command DoA { emits A }
  command DoB { emits B }
  actor Accountant { dispatches DoA, DoB }
  on A {
    publishes ledger.integration.c.v1 via "C ACL" when "opt"
  }
  on B {
    publishes ledger.integration.c.v1 via "C ACL"
  }
}
scenario "a" { step ledger.DoA by Accountant }
scenario "b" { step ledger.DoB by Accountant }
`
		wsMixed := loadWorkspaceFromSource(t, "mixed.choreo", mixedSrc)
		traceMissingC, cErr := choreo.Canonicalize([]choreo.RawNode{
			{ID: "a1", TraceID: "t1", FlowKey: "a", Actor: "Accountant", BC: "ledger", Kind: choreo.KindCommand, Name: "DoA", Outcome: choreo.OutcomeSucceeded},
			{ID: "a2", ParentID: "a1", TraceID: "t1", FlowKey: "a", BC: "ledger", Kind: choreo.KindEvent, Name: "A", Outcome: choreo.OutcomeSucceeded, Metadata: v1Meta},
			{ID: "b1", TraceID: "t2", FlowKey: "b", Actor: "Accountant", BC: "ledger", Kind: choreo.KindCommand, Name: "DoB", Outcome: choreo.OutcomeSucceeded},
			{ID: "b2", ParentID: "b1", TraceID: "t2", FlowKey: "b", BC: "ledger", Kind: choreo.KindEvent, Name: "B", Outcome: choreo.OutcomeSucceeded, Metadata: v1Meta},
		})
		if cErr != nil {
			t.Fatalf("Canonicalize: %v", cErr)
		}
		rep, vErr := spec.Verify(wsMixed, traceMissingC, spec.VerifyConfig{})
		if vErr != nil {
			t.Fatalf("Verify: %v", vErr)
		}
		var sawMissing bool
		for _, mm := range rep.Mismatches {
			if mm.Kind == "missing-contract" && strings.Contains(mm.Element, "ledger.integration.c.v1") {
				sawMissing = true
			}
		}
		if rep.OK || !sawMissing {
			t.Fatalf("expected missing-contract for unguarded publish after guarded, got %+v", rep.Mismatches)
		}
	})

	t.Run("non_structural_diff_reports_changed_guard", func(t *testing.T) {
		t.Parallel()
		wsHead := loadWorkspaceFromSource(t, "head.choreo", strings.ReplaceAll(baseSrc, `when "entry_type != reversal"`, `when "entry_type in (manual, settlement)"`))
		headSnap, cErr := spec.CompileSnapshot(wsHead)
		if cErr != nil {
			t.Fatalf("CompileSnapshot head: %v", cErr)
		}
		d, dErr := diff.Compare(specSnap, headSnap)
		if dErr != nil {
			t.Fatalf("diff non-structural: %v", dErr)
		}
		if d.Summary.AddedNodes != 0 || d.Summary.RemovedNodes != 0 || d.Summary.ChangedNodes != 1 {
			t.Fatalf("expected +0/-0/~1 for changed publish guard, got %+v", d.Summary)
		}
	})
}
