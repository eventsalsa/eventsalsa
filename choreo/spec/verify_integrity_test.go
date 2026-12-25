package spec_test

import (
	"slices"
	"strings"
	"testing"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/choreo/spec"
)

func hasMismatchKind(mismatches []spec.Mismatch, kind string) bool {
	for _, mm := range mismatches {
		if mm.Kind == kind {
			return true
		}
	}
	return false
}

func findMismatch(mismatches []spec.Mismatch, kind, elementSubstr string) (spec.Mismatch, bool) {
	for _, mm := range mismatches {
		if mm.Kind == kind && strings.Contains(mm.Element, elementSubstr) {
			return mm, true
		}
	}
	return spec.Mismatch{}, false
}

func TestVerify_SnapshotVersionValidation(t *testing.T) {
	t.Parallel()

	src := `
context orders {
  event OrderPlaced v1
  command PlaceOrder { emits OrderPlaced }
  actor Customer { dispatches PlaceOrder }
}
scenario "place" {
  flow orders.PlaceOrder by Customer -> succeeded {
    reaches orders.OrderPlaced
  }
}
`
	ws := loadWorkspaceFromSource(t, "version.choreo", src)
	base, err := spec.CompileSnapshot(ws)
	if err != nil {
		t.Fatalf("CompileSnapshot: %v", err)
	}

	for _, tc := range []struct {
		name    string
		version string
	}{
		{name: "empty version", version: ""},
		{name: "whitespace version", version: "   "},
		{name: "wrong version", version: "2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			snap := *base
			snap.Version = tc.version
			rep, vErr := spec.Verify(ws, &snap, spec.VerifyConfig{})
			if vErr != nil {
				t.Fatalf("Verify: %v", vErr)
			}
			if rep.OK {
				t.Fatalf("expected version-mismatch for %q, got OK", tc.version)
			}
			if _, ok := findMismatch(rep.Mismatches, "version-mismatch", "snapshot"); !ok {
				t.Fatalf("expected version-mismatch on snapshot, got %+v", rep.Mismatches)
			}
		})
	}
}

func TestVerify_RejectsEmptyAndDuplicateNodeIDsPreservingFirst(t *testing.T) {
	t.Parallel()

	src := `
context orders {
  event OrderPlaced v1
  command PlaceOrder { emits OrderPlaced }
  actor Customer { dispatches PlaceOrder }
}
scenario "place" {
  flow orders.PlaceOrder by Customer -> succeeded {
    reaches orders.OrderPlaced
  }
}
`
	ws := loadWorkspaceFromSource(t, "node_ids.choreo", src)
	base, err := spec.CompileSnapshot(ws)
	if err != nil {
		t.Fatalf("CompileSnapshot: %v", err)
	}

	t.Run("empty node ID", func(t *testing.T) {
		t.Parallel()
		snap := *base
		snap.Nodes = slices.Clone(base.Nodes)
		snap.Nodes = append(snap.Nodes, choreo.Node{
			ID:      "   ",
			TraceID: base.Flows[0].TraceID,
			FlowKey: "place",
			BC:      "orders",
			Kind:    choreo.KindEvent,
			Name:    "OrderPlaced",
		})
		rep, vErr := spec.Verify(ws, &snap, spec.VerifyConfig{})
		if vErr != nil {
			t.Fatalf("Verify: %v", vErr)
		}
		if rep.OK || !hasMismatchKind(rep.Mismatches, "invalid-node-id") {
			t.Fatalf("expected invalid-node-id mismatch, got %+v", rep.Mismatches)
		}
	})

	t.Run("duplicate node ID preserves first entry", func(t *testing.T) {
		t.Parallel()
		snap := *base
		snap.Nodes = slices.Clone(base.Nodes)
		dup := snap.Nodes[0]
		if dup.Kind != choreo.KindCommand {
			for i := range snap.Nodes {
				if snap.Nodes[i].Kind == choreo.KindCommand {
					dup = snap.Nodes[i]
					break
				}
			}
		}
		dup.Actor = "Mallory"
		snap.Nodes = append(snap.Nodes, dup)

		rep, vErr := spec.Verify(ws, &snap, spec.VerifyConfig{})
		if vErr != nil {
			t.Fatalf("Verify: %v", vErr)
		}
		if rep.OK || !hasMismatchKind(rep.Mismatches, "duplicate-node-id") {
			t.Fatalf("expected duplicate-node-id mismatch, got %+v", rep.Mismatches)
		}
		if hasMismatchKind(rep.Mismatches, "scenario-mismatch") {
			t.Fatalf("expected first node entry to remain preserved for scenario checks, got %+v", rep.Mismatches)
		}
	})
}

func TestVerify_RejectsInitiatorsOnDownstreamCommands(t *testing.T) {
	t.Parallel()

	src := `
context orders {
  event OrderPlaced v1
  event ReceiptSent v1
  command PlaceOrder { emits OrderPlaced }
  command SendReceipt { emits ReceiptSent }
  actor Customer { dispatches PlaceOrder }
  policy ReceiptPolicy {
    on OrderPlaced { dispatches SendReceipt }
  }
}
scenario "place" {
  flow orders.PlaceOrder by Customer -> succeeded {
    reaches orders.ReceiptSent
  }
}
`
	ws := loadWorkspaceFromSource(t, "downstream_init.choreo", src)
	base, err := spec.CompileSnapshot(ws)
	if err != nil {
		t.Fatalf("CompileSnapshot: %v", err)
	}

	cases := []struct {
		name     string
		mutate   func(n *choreo.Node)
		wantKind []string
	}{
		{
			name:     "single actor on downstream command",
			mutate:   func(n *choreo.Node) { n.Actor = "Customer" },
			wantKind: []string{"actor-mismatch"},
		},
		{
			name:     "multiple actors on downstream command",
			mutate:   func(n *choreo.Node) { n.Actors = []string{"Customer", "Admin"} },
			wantKind: []string{"actor-mismatch"},
		},
		{
			name:     "single external on downstream command",
			mutate:   func(n *choreo.Node) { n.External = "Stripe" },
			wantKind: []string{"external-mismatch"},
		},
		{
			name:     "multiple externals on downstream command",
			mutate:   func(n *choreo.Node) { n.Externals = []string{"Stripe", "Adyen"} },
			wantKind: []string{"external-mismatch"},
		},
		{
			name: "both actor and external on downstream command",
			mutate: func(n *choreo.Node) {
				n.Actor = "Customer"
				n.External = "Stripe"
			},
			wantKind: []string{"actor-mismatch", "external-mismatch"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			snap := *base
			snap.Nodes = slices.Clone(base.Nodes)
			mutated := false
			for i := range snap.Nodes {
				if snap.Nodes[i].Kind == choreo.KindCommand && snap.Nodes[i].Name == "SendReceipt" {
					tc.mutate(&snap.Nodes[i])
					mutated = true
				}
			}
			if !mutated {
				t.Fatal("failed to locate downstream command SendReceipt in compiled snapshot")
			}
			rep, vErr := spec.Verify(ws, &snap, spec.VerifyConfig{})
			if vErr != nil {
				t.Fatalf("Verify: %v", vErr)
			}
			if rep.OK {
				t.Fatalf("expected mismatch %v, got OK", tc.wantKind)
			}
			for _, kind := range tc.wantKind {
				if _, ok := findMismatch(rep.Mismatches, kind, "SendReceipt"); !ok {
					t.Errorf("expected %s on SendReceipt, got %+v", kind, rep.Mismatches)
				}
			}
		})
	}
}

func TestVerify_RequiresEveryDeclaredActorDispatch(t *testing.T) {
	t.Parallel()

	src := `
context orders {
  event OrderCanceled v1
  command CancelOrder { emits OrderCanceled }
  actor Customer { dispatches CancelOrder }
  actor SupportAgent { dispatches CancelOrder }
  external Stripe { dispatches CancelOrder via "Stripe ACL" }
}
scenario "stripe-cancel" {
  flow orders.CancelOrder from Stripe -> succeeded {
    reaches orders.OrderCanceled
  }
}
`
	ws := loadWorkspaceFromSource(t, "missing_actors.choreo", src)
	snap, err := spec.CompileSnapshot(ws)
	if err != nil {
		t.Fatalf("CompileSnapshot: %v", err)
	}

	rep, err := spec.Verify(ws, snap, spec.VerifyConfig{})
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if rep.OK {
		t.Fatal("expected missing-actor mismatches for unexercised actors")
	}
	for _, want := range []string{"actor Customer -> CancelOrder", "actor SupportAgent -> CancelOrder"} {
		if _, ok := findMismatch(rep.Mismatches, "missing-actor", want); !ok {
			t.Errorf("expected missing-actor %q, got %+v", want, rep.Mismatches)
		}
	}

	// AllowUnexercised skips missing-actor checks.
	relaxed, err := spec.Verify(ws, snap, spec.VerifyConfig{AllowUnexercised: true})
	if err != nil {
		t.Fatalf("Verify(AllowUnexercised): %v", err)
	}
	if !relaxed.OK {
		t.Fatalf("expected AllowUnexercised=true to pass, got %+v", relaxed.Mismatches)
	}

	// A multi-actor node satisfies every actor listed in EffectiveActors().
	multiWS := loadWorkspaceFromSource(t, "multi_actor.choreo", `
context orders {
  event OrderCanceled v1
  command CancelOrder { emits OrderCanceled }
  actor Customer { dispatches CancelOrder }
  actor SupportAgent { dispatches CancelOrder }
}
scenario "cancel" {
  flow orders.CancelOrder -> succeeded {
    reaches orders.OrderCanceled
  }
}
`)
	multiSnap, err := spec.CompileSnapshot(multiWS)
	if err != nil {
		t.Fatalf("CompileSnapshot(multi): %v", err)
	}
	multiRep, err := spec.Verify(multiWS, multiSnap, spec.VerifyConfig{})
	if err != nil {
		t.Fatalf("Verify(multi): %v", err)
	}
	if !multiRep.OK {
		t.Fatalf("expected multi-actor entry to satisfy all declared actors, got %+v", multiRep.Mismatches)
	}
}

func TestVerify_ScenarioCoverageAndUndeclaredFlows(t *testing.T) {
	t.Parallel()

	t.Run("no scenarios fails even with AllowUnexercised", func(t *testing.T) {
		t.Parallel()
		ws := loadWorkspaceFromSource(t, "no_scenarios.choreo", `
context orders {
  event OrderPlaced v1
  command PlaceOrder { emits OrderPlaced }
  actor Customer { dispatches PlaceOrder }
}
`)
		empty := &choreo.Snapshot{Version: choreo.SnapshotVersion}
		for _, allow := range []bool{false, true} {
			rep, err := spec.Verify(ws, empty, spec.VerifyConfig{AllowUnexercised: allow})
			if err != nil {
				t.Fatalf("Verify(AllowUnexercised=%t): %v", allow, err)
			}
			if rep.OK {
				t.Fatalf("expected missing-scenario with AllowUnexercised=%t, got OK", allow)
			}
			if _, ok := findMismatch(rep.Mismatches, "missing-scenario", "workspace"); !ok {
				t.Fatalf("expected missing-scenario on workspace, got %+v", rep.Mismatches)
			}
		}
	})

	t.Run("blank and undeclared live flowKeys are rejected", func(t *testing.T) {
		t.Parallel()
		ws := loadWorkspaceFromSource(t, "flow_keys.choreo", `
context orders {
  event OrderPlaced v1
  command PlaceOrder { emits OrderPlaced }
  actor Customer { dispatches PlaceOrder }
}
scenario "declared" {
  flow orders.PlaceOrder by Customer -> succeeded {
    reaches orders.OrderPlaced
  }
}
`)
		base, err := spec.CompileSnapshot(ws)
		if err != nil {
			t.Fatalf("CompileSnapshot: %v", err)
		}
		snap := *base
		snap.Flows = slices.Clone(base.Flows)
		snap.Flows = append(snap.Flows,
			choreo.Flow{
				TraceID: "trace-blank",
				FlowKey: "   ",
				BC:      "orders",
				Name:    "PlaceOrder",
				Outcome: choreo.OutcomeSucceeded,
			},
			choreo.Flow{
				TraceID: "trace-extra",
				FlowKey: "undeclared-key",
				BC:      "orders",
				Name:    "PlaceOrder",
				Outcome: choreo.OutcomeSucceeded,
			},
		)

		rep, err := spec.Verify(ws, &snap, spec.VerifyConfig{AllowUnexercised: true})
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		if rep.OK {
			t.Fatal("expected undeclared-flow mismatches")
		}
		if _, ok := findMismatch(rep.Mismatches, "undeclared-flow", "trace-blank"); !ok {
			t.Errorf("expected undeclared-flow for blank flowKey, got %+v", rep.Mismatches)
		}
		if _, ok := findMismatch(rep.Mismatches, "undeclared-flow", "undeclared-key"); !ok {
			t.Errorf("expected undeclared-flow for undeclared-key, got %+v", rep.Mismatches)
		}
	})
}
