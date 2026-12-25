package diff

import (
	"strings"
	"testing"

	"eventsalsa.dev/choreo"
)

func TestCompare_StrictFlowValidation(t *testing.T) {
	t.Parallel()

	validNode := choreo.Node{ID: "n1", TraceID: "t1", FlowKey: "f1", BC: "orders", Kind: choreo.KindCommand, Name: "Place", Outcome: choreo.OutcomeSucceeded}
	validFlow := choreo.Flow{TraceID: "t1", AnchorNodeID: "n1", FlowKey: "f1", BC: "orders", Kind: choreo.KindCommand, Name: "Place", Outcome: choreo.OutcomeSucceeded}

	t.Run("rejects blank base flow traceId", func(t *testing.T) {
		t.Parallel()
		base := &choreo.Snapshot{Flows: []choreo.Flow{{AnchorNodeID: "n1", BC: "orders", Kind: choreo.KindCommand, Name: "Place"}}}
		head := &choreo.Snapshot{Nodes: []choreo.Node{validNode}, Flows: []choreo.Flow{validFlow}}
		if _, err := Compare(base, head); err == nil || !strings.Contains(err.Error(), "empty traceId") {
			t.Fatalf("Compare error = %v, want empty traceId error", err)
		}
	})

	t.Run("rejects duplicate head flow traceId", func(t *testing.T) {
		t.Parallel()
		head := &choreo.Snapshot{Nodes: []choreo.Node{validNode}, Flows: []choreo.Flow{validFlow, validFlow}}
		if _, err := Compare(nil, head); err == nil || !strings.Contains(err.Error(), "duplicate head flow traceId") {
			t.Fatalf("Compare error = %v, want duplicate traceId error", err)
		}
	})

	t.Run("rejects duplicate base flow traceId", func(t *testing.T) {
		t.Parallel()
		base := &choreo.Snapshot{Nodes: []choreo.Node{validNode}, Flows: []choreo.Flow{validFlow, validFlow}}
		head := &choreo.Snapshot{Nodes: []choreo.Node{validNode}, Flows: []choreo.Flow{validFlow}}
		if _, err := Compare(base, head); err == nil || !strings.Contains(err.Error(), "duplicate base flow traceId") {
			t.Fatalf("Compare error = %v, want duplicate traceId error", err)
		}
	})

	t.Run("rejects head node missing from head flows", func(t *testing.T) {
		t.Parallel()
		head := &choreo.Snapshot{Nodes: []choreo.Node{validNode}}
		if _, err := Compare(nil, head); err == nil || !strings.Contains(err.Error(), "unknown head flow traceId") {
			t.Fatalf("Compare error = %v, want unknown head flow traceId error", err)
		}
	})

	t.Run("rejects removed node missing from base flows", func(t *testing.T) {
		t.Parallel()
		base := &choreo.Snapshot{Nodes: []choreo.Node{validNode}}
		head := &choreo.Snapshot{}
		if _, err := Compare(base, head); err == nil || !strings.Contains(err.Error(), "unknown base flow traceId") {
			t.Fatalf("Compare error = %v, want unknown base flow traceId error", err)
		}
	})

	t.Run("collectFlowStatusCounts rejects unknown status", func(t *testing.T) {
		t.Parallel()
		dn := []DiffNode{{Node: validNode, Status: Status("bogus")}}
		if _, err := collectFlowStatusCounts(nil, []choreo.Flow{validFlow}, dn); err == nil || !strings.Contains(err.Error(), "unknown diff status") {
			t.Fatalf("collectFlowStatusCounts error = %v, want unknown diff status error", err)
		}
	})
}

func TestRenderMarkdown_RejectsNilAndUnknownStatus(t *testing.T) {
	t.Parallel()

	t.Run("nil diff", func(t *testing.T) {
		t.Parallel()
		if _, err := RenderMarkdown(nil); err == nil || !strings.Contains(err.Error(), "cannot be nil") {
			t.Fatalf("RenderMarkdown(nil) error = %v, want nil error", err)
		}
	})

	t.Run("unknown flow status", func(t *testing.T) {
		t.Parallel()
		d := &ChoreographyDiff{
			Flows: []DiffFlow{{Name: "Place", Status: Status("invalid")}},
		}
		if _, err := RenderMarkdown(d); err == nil || !strings.Contains(err.Error(), "unknown diff status") {
			t.Fatalf("RenderMarkdown error = %v, want unknown diff status", err)
		}
	})

	t.Run("unknown status on non-contract node", func(t *testing.T) {
		t.Parallel()
		d := &ChoreographyDiff{
			Nodes: []DiffNode{{
				Node:   choreo.Node{ID: "cmd-1", BC: "orders", Kind: choreo.KindCommand, Name: "Place"},
				Status: Status("invalid"),
			}},
		}
		if _, err := RenderMarkdown(d); err == nil || !strings.Contains(err.Error(), "unknown diff status") {
			t.Fatalf("RenderMarkdown error = %v, want unknown diff status", err)
		}
	})

	t.Run("unknown edge status", func(t *testing.T) {
		t.Parallel()
		d := &ChoreographyDiff{
			Nodes: []DiffNode{
				{Node: choreo.Node{ID: "a", BC: "orders", Kind: choreo.KindCommand, Name: "A"}, Status: StatusUnchanged},
				{Node: choreo.Node{ID: "b", BC: "orders", Kind: choreo.KindEvent, Name: "B"}, Status: StatusUnchanged},
			},
			Edges: []DiffEdge{
				{Edge: choreo.Edge{From: "a", To: "b"}, Status: Status("invalid")},
			},
		}
		if _, err := RenderMarkdown(d); err == nil || !strings.Contains(err.Error(), "unknown diff status") {
			t.Fatalf("RenderMarkdown error = %v, want unknown diff status", err)
		}
	})

	t.Run("unknown edge status beyond 25-edge preview cap", func(t *testing.T) {
		t.Parallel()
		edges := make([]DiffEdge, 26)
		for i := range 25 {
			edges[i] = DiffEdge{Edge: choreo.Edge{From: "a", To: "b"}, Status: StatusAdded}
		}
		edges[25] = DiffEdge{Edge: choreo.Edge{From: "a", To: "b"}, Status: Status("invalid")}
		d := &ChoreographyDiff{Edges: edges}
		if _, err := RenderMarkdown(d); err == nil || !strings.Contains(err.Error(), "unknown diff status") {
			t.Fatalf("RenderMarkdown error = %v, want unknown diff status", err)
		}
	})
}
