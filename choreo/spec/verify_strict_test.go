package spec

import (
	"slices"
	"strings"
	"testing"

	"eventsalsa.dev/choreo"
)

func TestVerify_StrictFlowOutcomeAndDeterministicDiff(t *testing.T) {
	t.Parallel()

	src := `context orders {
  event OrderPlaced v1
  command PlaceOrder { emits OrderPlaced }
  actor Customer { dispatches PlaceOrder }
}

scenario "place" {
  step orders.PlaceOrder by Customer
}
`
	f, diags := ParseFile("strict.choreo", []byte(src))
	if len(diags) > 0 {
		t.Fatalf("unexpected parse diagnostics: %+v", diags)
	}
	ws := MergeFiles("", f)

	t.Run("empty flow outcome fails scenario step match", func(t *testing.T) {
		t.Parallel()
		live := &choreo.Snapshot{
			Version: choreo.SnapshotVersion,
			Nodes: []choreo.Node{
				{ID: "c1", TraceID: "t1", FlowKey: "place", Actor: "Customer", BC: "orders", Kind: choreo.KindCommand, Name: "PlaceOrder", Outcome: choreo.OutcomeSucceeded},
				{ID: "e1", ParentID: "c1", TraceID: "t1", FlowKey: "place", BC: "orders", Kind: choreo.KindEvent, Name: "OrderPlaced", Outcome: choreo.OutcomeSucceeded, Metadata: map[string]any{"eventVersion": 1}},
			},
			Edges: []choreo.Edge{{From: "c1", To: "e1", TraceID: "t1"}},
			Flows: []choreo.Flow{{TraceID: "t1", AnchorNodeID: "c1", FlowKey: "place", Actor: "Customer", BC: "orders", Kind: choreo.KindCommand, Name: "PlaceOrder", Outcome: "", NodeCount: 2}},
		}
		rep, err := Verify(ws, live, VerifyConfig{})
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		if rep.OK {
			t.Fatalf("expected empty flow outcome to fail Verify, got OK")
		}
		var sawOutcome bool
		for _, m := range rep.Mismatches {
			if m.Kind == "scenario-mismatch" && strings.Contains(m.Detail, `expected outcome "succeeded", got ""`) {
				sawOutcome = true
			}
		}
		if !sawOutcome {
			t.Fatalf("expected scenario-mismatch for empty outcome, got %+v", rep.Mismatches)
		}
	})

	t.Run("describeNodeListDiff is deterministic", func(t *testing.T) {
		t.Parallel()
		model, _, err := buildVerifyModel(ws)
		if err != nil {
			t.Fatalf("buildVerifyModel: %v", err)
		}
		nA := &choreo.Node{ID: "a", BC: "orders", Kind: choreo.KindEvent, Name: "OrderPlaced", Outcome: choreo.OutcomeSucceeded}
		nB := &choreo.Node{ID: "b", BC: "orders", Kind: choreo.KindCommand, Name: "PlaceOrder", Outcome: choreo.OutcomeRejected}
		t1 := buildTraceTree([]*choreo.Node{nA, nB})
		t2 := buildTraceTree([]*choreo.Node{nB, nA})
		emptyTree := buildTraceTree(nil)

		got1 := describeNodeListDiff(model, t1, []*choreo.Node{nA, nB}, emptyTree, nil)
		got2 := describeNodeListDiff(model, t2, []*choreo.Node{nB, nA}, emptyTree, nil)
		if got1 != got2 || !strings.Contains(got1, "cmd:orders:PlaceOrder") {
			t.Fatalf("describeNodeListDiff = (%q, %q), want identical sorted cmd:orders:PlaceOrder", got1, got2)
		}
	})

	t.Run("sortMismatches breaks ties by Detail", func(t *testing.T) {
		t.Parallel()
		items := []Mismatch{
			{Kind: "k", BC: "orders", Element: "e", Detail: "z-detail"},
			{Kind: "k", BC: "orders", Element: "e", Detail: "a-detail"},
		}
		sortMismatches(items)
		if !slices.Equal([]string{items[0].Detail, items[1].Detail}, []string{"a-detail", "z-detail"}) {
			t.Fatalf("sortMismatches = %+v, want a-detail before z-detail", items)
		}
	})
}
