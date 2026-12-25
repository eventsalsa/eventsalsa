package spec_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/choreo/diff"
	"eventsalsa.dev/choreo/spec"
)

func loadWorkspaceFromSource(t *testing.T, filename, src string) *spec.Workspace {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, filename), []byte(src), 0o600); err != nil {
		t.Fatalf("write spec: %v", err)
	}
	ws, diags, err := spec.LoadPath(dir)
	if err != nil || len(diags) > 0 {
		t.Fatalf("LoadPath: err=%v diags=%+v", err, diags)
	}
	return ws
}

func TestPolicyWhen_ParseFormatRoundTripAndContextualKeyword(t *testing.T) {
	t.Parallel()

	src := `context loans {
  external AuditAPI
  external LateAPI

  event LoanReturned v1
  event CopyRestocked v1
  event CopyQuarantined v1
  event LateFeeAssessed v1
  contract loans.integration.loan_returned.v1

  command ReturnLoan {
    emits LoanReturned
  }

  command RestockCopy {
    emits CopyRestocked
  }

  command QuarantineCopy {
    emits CopyQuarantined
  }

  command AssessLateFee {
    emits LateFeeAssessed
  }

  actor when {
    dispatches ReturnLoan
  }

  policy ReturnPolicy {
    on LoanReturned when "  copy is intact  " {
      dispatches RestockCopy
    }
    on LoanReturned when "copy is damaged" {
      dispatches QuarantineCopy
    }
    on contract loans.integration.loan_returned.v1 via "LoanReturned ACL" when "  returned late  " {
      dispatches AssessLateFee
      calls LateAPI via "Late API ACL"
    }
  }
}
`
	f, diags := spec.ParseFile("when.choreo", []byte(src))
	if len(diags) > 0 {
		t.Fatalf("unexpected parse diagnostics: %+v", diags)
	}
	pol := f.Contexts[0].Policies[0]
	if len(pol.EventRules) != 2 {
		t.Fatalf("expected 2 event rules, got %d", len(pol.EventRules))
	}
	if pol.EventRules[0].When != "copy is intact" {
		t.Fatalf("expected trimmed guard 'copy is intact', got %q", pol.EventRules[0].When)
	}
	if pol.EventRules[1].When != "copy is damaged" {
		t.Fatalf("expected guard 'copy is damaged', got %q", pol.EventRules[1].When)
	}
	if len(pol.ContractRules) != 1 || pol.ContractRules[0].When != "returned late" {
		t.Fatalf("expected trimmed contract guard 'returned late', got %+v", pol.ContractRules)
	}
	if f.Contexts[0].Actors[0].Name != "when" {
		t.Fatalf("expected contextual identifier 'when' as actor name, got %q", f.Contexts[0].Actors[0].Name)
	}

	formatted := string(spec.FormatFile(f))
	for _, want := range []string{
		`actor when {`,
		`on LoanReturned when "copy is intact" {`,
		`on LoanReturned when "copy is damaged" {`,
		`on contract loans.integration.loan_returned.v1 via "LoanReturned ACL" when "returned late" {`,
	} {
		if !strings.Contains(formatted, want) {
			t.Fatalf("formatted output missing %q:\n%s", want, formatted)
		}
	}

	f2, diags2 := spec.ParseFile("when.choreo", []byte(formatted))
	if len(diags2) > 0 {
		t.Fatalf("round-trip parse diagnostics: %+v", diags2)
	}
	formatted2 := string(spec.FormatFile(f2))
	if formatted2 != formatted {
		t.Fatalf("format not idempotent:\n---first---\n%s\n---second---\n%s", formatted, formatted2)
	}
}

func TestPolicyWhen_ParseErrors(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		rule string
		want string
	}{
		{
			name: "empty event guard",
			rule: `on LoanReturned when "" { dispatches RestockCopy }`,
			want: "must not be empty",
		},
		{
			name: "whitespace event guard",
			rule: `on LoanReturned when "   \t " { dispatches RestockCopy }`,
			want: "must not be empty",
		},
		{
			name: "missing event guard string",
			rule: `on LoanReturned when { dispatches RestockCopy }`,
			want: "expected string policy guard condition",
		},
		{
			name: "empty contract guard",
			rule: `on contract loans.integration.x.v1 when "" { dispatches RestockCopy }`,
			want: "must not be empty",
		},
		{
			name: "missing contract guard string after via",
			rule: `on contract loans.integration.x.v1 via "ACL" when RestockCopy { dispatches RestockCopy }`,
			want: "expected string policy guard condition",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			src := `context loans {
  policy P {
    ` + tc.rule + `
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

func TestPolicyWhen_CompilationSemantics(t *testing.T) {
	t.Parallel()

	src := `
context loans {
  actor Clerk
  external AuditAPI

  event LoanReturned v1
  event CopyRestocked v1
  event CopyQuarantined v1
  event LateFeeAssessed v1
  event AuditLogged v1
  contract loans.integration.loan_returned.v1

  command ReturnLoan { emits LoanReturned }
  actor Clerk { dispatches ReturnLoan }
  command RestockCopy { emits CopyRestocked }
  command QuarantineCopy { emits CopyQuarantined }
  command AssessLateFee { emits LateFeeAssessed }
  command LogAudit { emits AuditLogged }

  on LoanReturned {
    publishes loans.integration.loan_returned.v1 via "LoanReturned Outbound ACL"
  }

  policy AuditPolicy {
    on LoanReturned {
      dispatches LogAudit
      calls AuditAPI via "Audit ACL"
    }
  }

  policy FanoutPolicyB {
    on LoanReturned {
      calls AuditAPI via "Audit B ACL"
    }
  }

  policy ReturnPolicy {
    on LoanReturned when "copy is intact" {
      dispatches RestockCopy
    }
    on LoanReturned when "copy is damaged" {
      dispatches QuarantineCopy
    }
  }

  policy LateFeePolicy {
    on LoanReturned when "returned after due date" {
      dispatches AssessLateFee
    }
  }
}

context archive {
  event AlwaysArchived v1
  event ConditionalArchived v1
  event SecondConditionalArchived v1
  command AlwaysArchive { emits AlwaysArchived }
  command CondArchive { emits ConditionalArchived }
  command SecondCondArchive { emits SecondConditionalArchived }

  policy AlwaysArchivePolicy {
    on contract loans.integration.loan_returned.v1 via "Always ACL" {
      dispatches AlwaysArchive
    }
  }
  policy CondArchivePolicy {
    on contract loans.integration.loan_returned.v1 via "Cond ACL" when "flag A" {
      dispatches CondArchive
    }
  }
  policy SecondCondArchivePolicy {
    on contract loans.integration.loan_returned.v1 via "Second ACL" when "flag B" {
      dispatches SecondCondArchive
    }
  }
}

scenario "fanout-unguarded-preserved" {
  step loans.ReturnLoan by Clerk
}

scenario "single-guarded-plus-unguarded" {
  step loans.ReturnLoan by Clerk {
    loans.ReturnPolicy when "copy is intact"
  }
}

scenario "overlapping-guards-same-policy-multi" {
  step loans.ReturnLoan by Clerk {
    loans.ReturnPolicy when "copy is intact"
    loans.ReturnPolicy when "copy is damaged"
    loans.LateFeePolicy when "returned after due date"
  }
}

scenario "contract-guarded-with-unguarded" {
  step loans.ReturnLoan by Clerk {
    archive.CondArchivePolicy when "flag A"
  }
}
`
	ws := loadWorkspaceFromSource(t, "policy_when.choreo", src)
	snap, err := spec.CompileSnapshot(ws)
	if err != nil {
		t.Fatalf("CompileSnapshot: %v", err)
	}

	flowNodesByName := func(flowKey string) map[string][]choreo.Node {
		out := make(map[string][]choreo.Node)
		for _, n := range snap.Nodes {
			if n.FlowKey == flowKey {
				out[n.Name] = append(out[n.Name], n)
			}
		}
		return out
	}

	// 1. Unguarded fan-out is preserved; unmatched guarded rules are pruned.
	fanout := flowNodesByName("fanout-unguarded-preserved")
	for _, want := range []string{"AuditPolicy", "FanoutPolicyB", "AlwaysArchivePolicy"} {
		if len(fanout[want]) == 0 {
			t.Fatalf("fanout missing unguarded policy %q: %+v", want, fanout)
		}
	}
	for _, drop := range []string{"ReturnPolicy", "LateFeePolicy", "CondArchivePolicy", "SecondCondArchivePolicy"} {
		if len(fanout[drop]) != 0 {
			t.Fatalf("fanout must not emit unmatched guarded policy %q: %+v", drop, fanout)
		}
	}

	// 2. Single guarded match prunes sibling guarded rules while keeping all unguarded fan-out policies.
	single := flowNodesByName("single-guarded-plus-unguarded")
	if len(single["AuditPolicy"]) == 0 || len(single["FanoutPolicyB"]) == 0 {
		t.Fatalf("unguarded sibling policies must be preserved alongside matched guard: %+v", single)
	}
	if len(single["ReturnPolicy"]) != 1 {
		t.Fatalf("expected exactly 1 ReturnPolicy node, got %d", len(single["ReturnPolicy"]))
	}
	if got := single["ReturnPolicy"][0].Metadata["when"]; got != "copy is intact" {
		t.Fatalf("expected ReturnPolicy metadata[when]='copy is intact', got %v", got)
	}
	if len(single["CopyQuarantined"]) != 0 || len(single["LateFeePolicy"]) != 0 {
		t.Fatalf("expected unmatched guarded sibling rules to be pruned: %+v", single)
	}
	if single["AuditPolicy"][0].Metadata != nil {
		t.Fatalf("expected unguarded policy metadata to be nil, got %+v", single["AuditPolicy"][0].Metadata)
	}

	// 3. Overlapping guards including two guarded rules inside one policy (ReturnPolicy & ReturnPolicy#2).
	multi := flowNodesByName("overlapping-guards-same-policy-multi")
	if len(multi["LateFeePolicy"]) != 1 || multi["LateFeePolicy"][0].Metadata["when"] != "returned after due date" {
		t.Fatalf("expected LateFeePolicy with guard metadata, got %+v", multi["LateFeePolicy"])
	}
	var returnIDs []string
	guardsByID := make(map[string]string)
	for _, n := range snap.Nodes {
		if n.FlowKey == "overlapping-guards-same-policy-multi" && n.Kind == choreo.KindPolicy && n.Name == "ReturnPolicy" {
			w, ok := n.Metadata["when"].(string)
			if !ok {
				t.Fatalf("expected string metadata[when] on %s, got %T (%v)", n.ID, n.Metadata["when"], n.Metadata["when"])
			}
			returnIDs = append(returnIDs, n.ID)
			guardsByID[n.ID] = w
		}
	}
	if len(returnIDs) != 2 {
		t.Fatalf("expected 2 ReturnPolicy nodes (ReturnPolicy & ReturnPolicy#2), got %v", guardsByID)
	}
	var hasBase, hasSecond, hasIntact, hasDamaged bool
	for _, id := range returnIDs {
		if strings.HasSuffix(id, "policy:ReturnPolicy:overlapping-guards-same-policy-multi:") {
			hasBase = true
		}
		if strings.HasSuffix(id, "policy:ReturnPolicy:overlapping-guards-same-policy-multi:#2") {
			hasSecond = true
		}
		switch guardsByID[id] {
		case "copy is intact":
			hasIntact = true
		case "copy is damaged":
			hasDamaged = true
		}
	}
	if !hasBase || !hasSecond || !hasIntact || !hasDamaged {
		t.Fatalf("unexpected ReturnPolicy IDs/guard metadata: %v", guardsByID)
	}

	// 4. Contract rules: unguarded subscriber always retained; matched guarded subscriber retained; unmatched pruned.
	ctFlow := flowNodesByName("contract-guarded-with-unguarded")
	if len(ctFlow["AlwaysArchivePolicy"]) != 1 || len(ctFlow["CondArchivePolicy"]) != 1 {
		t.Fatalf("expected unguarded + matched guarded contract subscribers, got %+v", ctFlow)
	}
	if got := ctFlow["CondArchivePolicy"][0].Metadata["when"]; got != "flag A" {
		t.Fatalf("expected CondArchivePolicy metadata[when]='flag A', got %v", got)
	}
	if len(ctFlow["SecondCondArchivePolicy"]) != 0 {
		t.Fatalf("expected unmatched guarded contract subscriber to be pruned: %+v", ctFlow)
	}
}

func TestPolicyWhen_VerifyAndDiffParity(t *testing.T) {
	t.Parallel()

	baseSrc := `
context loans {
  actor Clerk
  event LoanReturned v1
  event CopyRestocked v1
  event CopyQuarantined v1

  command ReturnLoan { emits LoanReturned }
  actor Clerk { dispatches ReturnLoan }
  command RestockCopy { emits CopyRestocked }
  command QuarantineCopy { emits CopyQuarantined }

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
}

scenario "return-good" {
  step loans.ReturnLoan by Clerk {
    loans.RestockPolicy when "copy is intact"
  }
}
scenario "return-damaged" {
  step loans.ReturnLoan by Clerk {
    loans.DamagePolicy when "copy is damaged"
  }
}
`
	wsBase := loadWorkspaceFromSource(t, "base.choreo", baseSrc)
	specSnap, err := spec.CompileSnapshot(wsBase)
	if err != nil {
		t.Fatalf("CompileSnapshot base: %v", err)
	}

	// Live trace snapshot omits metadata["when"] completely.
	v1 := map[string]any{"eventVersion": 1}
	traceSnap, err := choreo.Canonicalize([]choreo.RawNode{
		{ID: "c1", TraceID: "t1", FlowKey: "return-good", Actor: "Clerk", BC: "loans", Kind: choreo.KindCommand, Name: "ReturnLoan", Outcome: choreo.OutcomeSucceeded},
		{ID: "e1", ParentID: "c1", TraceID: "t1", FlowKey: "return-good", BC: "loans", Kind: choreo.KindEvent, Name: "LoanReturned", Outcome: choreo.OutcomeSucceeded, Metadata: v1},
		{ID: "p1", ParentID: "e1", TraceID: "t1", FlowKey: "return-good", BC: "loans", Kind: choreo.KindPolicy, Name: "RestockPolicy", Outcome: choreo.OutcomeSucceeded},
		{ID: "c2", ParentID: "p1", TraceID: "t1", FlowKey: "return-good", BC: "loans", Kind: choreo.KindCommand, Name: "RestockCopy", Outcome: choreo.OutcomeSucceeded},
		{ID: "e2", ParentID: "c2", TraceID: "t1", FlowKey: "return-good", BC: "loans", Kind: choreo.KindEvent, Name: "CopyRestocked", Outcome: choreo.OutcomeSucceeded, Metadata: v1},

		{ID: "c3", TraceID: "t2", FlowKey: "return-damaged", Actor: "Clerk", BC: "loans", Kind: choreo.KindCommand, Name: "ReturnLoan", Outcome: choreo.OutcomeSucceeded},
		{ID: "e3", ParentID: "c3", TraceID: "t2", FlowKey: "return-damaged", BC: "loans", Kind: choreo.KindEvent, Name: "LoanReturned", Outcome: choreo.OutcomeSucceeded, Metadata: v1},
		{ID: "p2", ParentID: "e3", TraceID: "t2", FlowKey: "return-damaged", BC: "loans", Kind: choreo.KindPolicy, Name: "DamagePolicy", Outcome: choreo.OutcomeSucceeded},
		{ID: "c4", ParentID: "p2", TraceID: "t2", FlowKey: "return-damaged", BC: "loans", Kind: choreo.KindCommand, Name: "QuarantineCopy", Outcome: choreo.OutcomeSucceeded},
		{ID: "e4", ParentID: "c4", TraceID: "t2", FlowKey: "return-damaged", BC: "loans", Kind: choreo.KindEvent, Name: "CopyQuarantined", Outcome: choreo.OutcomeSucceeded, Metadata: v1},
	})
	if err != nil {
		t.Fatalf("Canonicalize trace: %v", err)
	}

	report, err := spec.Verify(wsBase, traceSnap, spec.VerifyConfig{})
	if err != nil {
		t.Fatalf("spec.Verify error: %v", err)
	}
	if !report.OK {
		t.Fatalf("expected spec.Verify to pass when trace omits metadata[when], got mismatches: %+v", report.Mismatches)
	}

	structDiff, err := diff.Compare(specSnap, traceSnap, diff.WithStructural())
	if err != nil {
		t.Fatalf("diff structural: %v", err)
	}
	if structDiff.Summary.AddedNodes != 0 || structDiff.Summary.RemovedNodes != 0 || structDiff.Summary.ChangedNodes != 0 {
		t.Fatalf("expected structural diff +0/-0/~0, got %+v", structDiff.Summary)
	}

	// Non-structural spec-vs-spec diffs must report ~1 when a guard is changed, removed, or added.
	t.Run("changed guard", func(t *testing.T) {
		t.Parallel()
		wsHead := loadWorkspaceFromSource(t, "head.choreo", strings.ReplaceAll(baseSrc, `when "copy is intact"`, `when "copy is undamaged"`))
		headSnap, cErr := spec.CompileSnapshot(wsHead)
		if cErr != nil {
			t.Fatalf("CompileSnapshot head: %v", cErr)
		}
		d, dErr := diff.Compare(specSnap, headSnap)
		if dErr != nil {
			t.Fatalf("diff non-structural: %v", dErr)
		}
		if d.Summary.AddedNodes != 0 || d.Summary.RemovedNodes != 0 || d.Summary.ChangedNodes != 1 {
			t.Fatalf("expected +0/-0/~1, got %+v", d.Summary)
		}
	})

	// Removing a guard on a multi-scenario spec turns the policy into unguarded fan-out
	// (3 nodes added in return-damaged; unused 'when' rule in return-good is dropped).
	t.Run("removed guard expands fanout in multi-scenario spec", func(t *testing.T) {
		t.Parallel()
		headSrc := strings.Replace(baseSrc, ` when "copy is intact"`, "", 1)
		headSrc = strings.Replace(headSrc, " {\n    loans.RestockPolicy when \"copy is intact\"\n  }", "", 1)
		wsHead := loadWorkspaceFromSource(t, "head.choreo", headSrc)
		headSnap, cErr := spec.CompileSnapshot(wsHead)
		if cErr != nil {
			t.Fatalf("CompileSnapshot head: %v", cErr)
		}
		d, dErr := diff.Compare(specSnap, headSnap)
		if dErr != nil {
			t.Fatalf("diff removed guard multi: %v", dErr)
		}
		if d.Summary.ChangedNodes != 1 || d.Summary.AddedNodes != 3 || d.Summary.RemovedNodes != 0 {
			t.Fatalf("expected +3/-0/~1 when removing guard enables fan-out, got %+v", d.Summary)
		}
	})

	// Isolated single-policy spec verifies pure +0/-0/~1 for added and removed guards.
	singlePolicyWithGuard := `
context loans {
  actor Clerk
  event LoanReturned v1
  event CopyRestocked v1
  command ReturnLoan { emits LoanReturned }
  actor Clerk { dispatches ReturnLoan }
  command RestockCopy { emits CopyRestocked }
  policy RestockPolicy {
    on LoanReturned when "copy is intact" {
      dispatches RestockCopy
    }
  }
}
scenario "return-good" {
  step loans.ReturnLoan by Clerk {
    loans.RestockPolicy when "copy is intact"
  }
}
`
	singlePolicyNoGuard := strings.Replace(singlePolicyWithGuard, ` when "copy is intact"`, "", 1)
	singlePolicyNoGuard = strings.Replace(singlePolicyNoGuard, " {\n    loans.RestockPolicy when \"copy is intact\"\n  }", "", 1)
	wsWithGuard := loadWorkspaceFromSource(t, "with_guard.choreo", singlePolicyWithGuard)
	wsNoGuard := loadWorkspaceFromSource(t, "no_guard.choreo", singlePolicyNoGuard)
	withGuardSnap, err := spec.CompileSnapshot(wsWithGuard)
	if err != nil {
		t.Fatalf("CompileSnapshot with guard: %v", err)
	}
	noGuardSnap, err := spec.CompileSnapshot(wsNoGuard)
	if err != nil {
		t.Fatalf("CompileSnapshot no guard: %v", err)
	}

	t.Run("removed guard", func(t *testing.T) {
		t.Parallel()
		d, dErr := diff.Compare(withGuardSnap, noGuardSnap)
		if dErr != nil {
			t.Fatalf("diff removed guard: %v", dErr)
		}
		if d.Summary.AddedNodes != 0 || d.Summary.RemovedNodes != 0 || d.Summary.ChangedNodes != 1 {
			t.Fatalf("expected +0/-0/~1, got %+v", d.Summary)
		}
	})

	t.Run("added guard", func(t *testing.T) {
		t.Parallel()
		d, dErr := diff.Compare(noGuardSnap, withGuardSnap)
		if dErr != nil {
			t.Fatalf("diff added guard: %v", dErr)
		}
		if d.Summary.AddedNodes != 0 || d.Summary.RemovedNodes != 0 || d.Summary.ChangedNodes != 1 {
			t.Fatalf("expected +0/-0/~1, got %+v", d.Summary)
		}
	})
}
