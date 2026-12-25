package diff_test

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/choreo/diff"
)

func TestReadDiffFile_ValidRoundTrips(t *testing.T) {
	t.Parallel()

	emptySnap := &choreo.Snapshot{
		Version:     choreo.SnapshotVersion,
		GeneratedAt: choreo.DefaultCanonicalTimestamp,
	}

	makeEvolutionSnap := func(contract, ieName, mapping string) *choreo.Snapshot {
		raw := []choreo.RawNode{
			{ID: "c1", TraceID: "t1", FlowKey: "order", Actor: "Customer", BC: "ordering", Kind: choreo.KindCommand, Name: "PlaceOrder", Outcome: choreo.OutcomeSucceeded},
			{ID: "e1", ParentID: "c1", TraceID: "t1", FlowKey: "order", BC: "ordering", Kind: choreo.KindEvent, Name: "OrderPlaced", Outcome: choreo.OutcomeSucceeded},
			{ID: "ie1", ParentID: "e1", TraceID: "t1", FlowKey: "order", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryIntegrationEvent, Contract: contract, Name: ieName, Mapping: mapping, Outcome: choreo.OutcomeSucceeded},
			{ID: "in1", ParentID: "ie1", TraceID: "t1", FlowKey: "order", BC: "payments", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryInboundACL, Contract: contract, Name: "OrderPlacedACL", Outcome: choreo.OutcomeSucceeded},
			{ID: "p1", ParentID: "in1", TraceID: "t1", FlowKey: "order", BC: "payments", Kind: choreo.KindPolicy, Name: "ChargePolicy", Outcome: choreo.OutcomeSucceeded},
		}
		snap, err := choreo.Canonicalize(raw)
		if err != nil {
			t.Fatalf("Canonicalize: %v", err)
		}
		return snap
	}

	cases := []struct {
		name  string
		build func(t *testing.T) *diff.ChoreographyDiff
	}{
		{
			name: "empty",
			build: func(t *testing.T) *diff.ChoreographyDiff {
				d, err := diff.Compare(emptySnap, emptySnap)
				if err != nil {
					t.Fatalf("Compare empty: %v", err)
				}
				return d
			},
		},
		{
			name: "populated_with_removed_and_changed_contracts",
			build: func(t *testing.T) *diff.ChoreographyDiff {
				base := sampleSnapshot(t, true, true, false)
				head := sampleSnapshot(t, true, false, true)
				d, err := diff.Compare(base, head, diff.WithRefs("main", "feat/check"))
				if err != nil {
					t.Fatalf("Compare populated: %v", err)
				}
				return d
			},
		},
		{
			name: "contract_evolution",
			build: func(t *testing.T) *diff.ChoreographyDiff {
				base := makeEvolutionSnap("ordering.order_placed.v1", "OrderPlaced v1", "v1 mapping")
				head := makeEvolutionSnap("ordering.order_placed.v2", "OrderPlaced v2", "v2 mapping")
				d, err := diff.Compare(base, head)
				if err != nil {
					t.Fatalf("Compare evolution: %v", err)
				}
				return d
			},
		},
		{
			name: "contract_evolution_structural",
			build: func(t *testing.T) *diff.ChoreographyDiff {
				base := makeEvolutionSnap("ordering.order_placed.v1", "OrderPlaced v1", "v1 mapping")
				head := makeEvolutionSnap("ordering.order_placed.v2", "OrderPlaced v2", "v2 mapping")
				d, err := diff.Compare(base, head, diff.WithStructural())
				if err != nil {
					t.Fatalf("Compare evolution structural: %v", err)
				}
				return d
			},
		},
		{
			name: "nil_base_all_added",
			build: func(t *testing.T) *diff.ChoreographyDiff {
				head := sampleSnapshot(t, true, true, false)
				d, err := diff.Compare(nil, head)
				if err != nil {
					t.Fatalf("Compare nil base: %v", err)
				}
				return d
			},
		},
		{
			name: "contract_field_changes",
			build: func(t *testing.T) *diff.ChoreographyDiff {
				base, err := choreo.Canonicalize([]choreo.RawNode{
					{ID: "c1", TraceID: "t1", FlowKey: "f", BC: "ordering", Kind: choreo.KindCommand, Name: "Place", Outcome: choreo.OutcomeSucceeded},
					{ID: "b1", ParentID: "c1", TraceID: "t1", FlowKey: "f", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryOutboundACL, Contract: "ordering.v1", Name: "Out", Mapping: "old", Outcome: choreo.OutcomeSucceeded},
				})
				if err != nil {
					t.Fatalf("Canonicalize base: %v", err)
				}
				head, err := choreo.Canonicalize([]choreo.RawNode{
					{ID: "c1", TraceID: "t1", FlowKey: "f", BC: "ordering", Kind: choreo.KindCommand, Name: "Place", Outcome: choreo.OutcomeSucceeded},
					{ID: "b1", ParentID: "c1", TraceID: "t1", FlowKey: "f", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryOutboundACL, Contract: "ordering.v1", Name: "Out", Mapping: "new", Outcome: choreo.OutcomeSucceeded},
				})
				if err != nil {
					t.Fatalf("Canonicalize head: %v", err)
				}
				d, err := diff.Compare(base, head)
				if err != nil {
					t.Fatalf("Compare contract field change: %v", err)
				}
				return d
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			want := tc.build(t)
			path := filepath.Join(t.TempDir(), "diff.json")
			if err := diff.WriteDiffFile(path, want); err != nil {
				t.Fatalf("WriteDiffFile: %v", err)
			}
			got, err := diff.ReadDiffFile(path)
			if err != nil {
				t.Fatalf("ReadDiffFile: %v", err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("round-trip mismatch:\ngot:  %+v\nwant: %+v", got, want)
			}
		})
	}
}

func TestReadDiffFile_RejectsInvalidArtifacts(t *testing.T) {
	t.Parallel()

	baseValid := func(t *testing.T) *diff.ChoreographyDiff {
		t.Helper()
		base := sampleSnapshot(t, true, true, false)
		head := sampleSnapshot(t, true, false, true)
		d, err := diff.Compare(base, head)
		if err != nil {
			t.Fatalf("Compare: %v", err)
		}
		return d
	}

	rawCases := []struct {
		name    string
		content string
		wantErr string
	}{
		{name: "empty_object", content: `{}`, wantErr: "unsupported version"},
		{name: "null_json", content: `null`, wantErr: "unsupported version"},
		{name: "malformed_json", content: `{not-json`, wantErr: "decode diff"},
		{name: "wrong_version", content: `{"version":"99","nodes":[],"edges":[],"flows":[],"summary":{}}`, wantErr: "unsupported version"},
		{name: "missing_slices", content: `{"version":"1"}`, wantErr: "nodes cannot be nil"},
	}

	for _, tc := range rawCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "diff.json")
			if err := os.WriteFile(path, []byte(tc.content), 0o600); err != nil {
				t.Fatalf("WriteFile: %v", err)
			}
			_, err := diff.ReadDiffFile(path)
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error = %q, want substring %q", err.Error(), tc.wantErr)
			}
		})
	}

	t.Run("missing_file", func(t *testing.T) {
		t.Parallel()
		_, err := diff.ReadDiffFile(filepath.Join(t.TempDir(), "does-not-exist.json"))
		if err == nil || !strings.Contains(err.Error(), "read diff") {
			t.Fatalf("expected read diff error, got %v", err)
		}
	})

	mutationCases := []struct {
		name    string
		mutate  func(*diff.ChoreographyDiff)
		wantErr string
	}{
		{name: "nil_edges", mutate: func(d *diff.ChoreographyDiff) { d.Edges = nil }, wantErr: "edges cannot be nil"},
		{name: "nil_flows", mutate: func(d *diff.ChoreographyDiff) { d.Flows = nil }, wantErr: "flows cannot be nil"},
		{name: "node_empty_id", mutate: func(d *diff.ChoreographyDiff) { d.Nodes[0].ID = "" }, wantErr: "id cannot be empty"},
		{name: "node_duplicate_id", mutate: func(d *diff.ChoreographyDiff) { d.Nodes[1].ID = d.Nodes[0].ID }, wantErr: "duplicate id"},
		{name: "node_empty_trace_id", mutate: func(d *diff.ChoreographyDiff) { d.Nodes[0].TraceID = "  " }, wantErr: "traceId cannot be empty"},
		{name: "node_empty_name", mutate: func(d *diff.ChoreographyDiff) { d.Nodes[0].Name = "" }, wantErr: "name cannot be empty"},
		{name: "node_invalid_kind", mutate: func(d *diff.ChoreographyDiff) { d.Nodes[0].Kind = "bogus" }, wantErr: "invalid kind"},
		{name: "node_invalid_outcome", mutate: func(d *diff.ChoreographyDiff) { d.Nodes[0].Outcome = "pending" }, wantErr: "invalid outcome"},
		{name: "node_invalid_status", mutate: func(d *diff.ChoreographyDiff) { d.Nodes[0].Status = "renamed" }, wantErr: "invalid status"},
		{
			name: "changed_node_empty_fields",
			mutate: func(d *diff.ChoreographyDiff) {
				for i := range d.Nodes {
					if d.Nodes[i].Status == diff.StatusChanged {
						d.Nodes[i].ChangedFields = nil
						return
					}
				}
			},
			wantErr: "requires non-empty changedFields",
		},
		{
			name: "unchanged_node_with_fields",
			mutate: func(d *diff.ChoreographyDiff) {
				for i := range d.Nodes {
					if d.Nodes[i].Status == diff.StatusUnchanged {
						d.Nodes[i].ChangedFields = []diff.FieldChange{{Field: "name", Before: "a", After: "b"}}
						return
					}
				}
			},
			wantErr: "must not carry changedFields",
		},
		{
			name: "changed_field_empty_name",
			mutate: func(d *diff.ChoreographyDiff) {
				for i := range d.Nodes {
					if d.Nodes[i].Status == diff.StatusChanged {
						d.Nodes[i].ChangedFields[0].Field = ""
						return
					}
				}
			},
			wantErr: "field cannot be empty",
		},
		{name: "edge_empty_from", mutate: func(d *diff.ChoreographyDiff) { d.Edges[0].From = "" }, wantErr: "from cannot be empty"},
		{name: "edge_empty_to", mutate: func(d *diff.ChoreographyDiff) { d.Edges[0].To = "" }, wantErr: "to cannot be empty"},
		{name: "edge_empty_trace_id", mutate: func(d *diff.ChoreographyDiff) { d.Edges[0].TraceID = "" }, wantErr: "traceId cannot be empty"},
		{name: "edge_invalid_status", mutate: func(d *diff.ChoreographyDiff) { d.Edges[0].Status = "moved" }, wantErr: "invalid status"},
		{name: "flow_empty_trace_id", mutate: func(d *diff.ChoreographyDiff) { d.Flows[0].TraceID = "" }, wantErr: "traceId cannot be empty"},
		{name: "flow_empty_anchor_id", mutate: func(d *diff.ChoreographyDiff) { d.Flows[0].AnchorNodeID = "" }, wantErr: "anchorNodeId cannot be empty"},
		{name: "flow_empty_name", mutate: func(d *diff.ChoreographyDiff) { d.Flows[0].Name = "" }, wantErr: "name cannot be empty"},
		{name: "flow_invalid_kind", mutate: func(d *diff.ChoreographyDiff) { d.Flows[0].Kind = "workflow" }, wantErr: "invalid kind"},
		{name: "flow_invalid_outcome", mutate: func(d *diff.ChoreographyDiff) { d.Flows[0].Outcome = "unknown" }, wantErr: "invalid outcome"},
		{name: "flow_invalid_status", mutate: func(d *diff.ChoreographyDiff) { d.Flows[0].Status = "touched" }, wantErr: "invalid status"},
		{name: "flow_negative_counts", mutate: func(d *diff.ChoreographyDiff) { d.Flows[0].Added = -1 }, wantErr: "must be non-negative"},
		{name: "summary_negative", mutate: func(d *diff.ChoreographyDiff) { d.Summary.RemovedNodes = -1 }, wantErr: "cannot be negative"},
		{name: "summary_mismatch_added_nodes", mutate: func(d *diff.ChoreographyDiff) { d.Summary.AddedNodes++ }, wantErr: "summary mismatch"},
		{name: "summary_mismatch_removed_nodes", mutate: func(d *diff.ChoreographyDiff) { d.Summary.RemovedNodes = 0 }, wantErr: "summary mismatch"},
		{name: "summary_mismatch_changed_nodes", mutate: func(d *diff.ChoreographyDiff) { d.Summary.ChangedNodes++ }, wantErr: "summary mismatch"},
		{name: "summary_mismatch_unchanged_nodes", mutate: func(d *diff.ChoreographyDiff) { d.Summary.UnchangedNodes++ }, wantErr: "summary mismatch"},
		{name: "summary_mismatch_added_edges", mutate: func(d *diff.ChoreographyDiff) { d.Summary.AddedEdges++ }, wantErr: "summary mismatch"},
		{name: "summary_mismatch_removed_edges", mutate: func(d *diff.ChoreographyDiff) { d.Summary.RemovedEdges = 0 }, wantErr: "summary mismatch"},
		{name: "summary_mismatch_changed_contracts", mutate: func(d *diff.ChoreographyDiff) { d.Summary.ChangedContracts = 0 }, wantErr: "summary mismatch"},
		{name: "summary_mismatch_removed_contracts", mutate: func(d *diff.ChoreographyDiff) { d.Summary.RemovedContracts = 0 }, wantErr: "summary mismatch"},
		{name: "summary_mismatch_touched_flows", mutate: func(d *diff.ChoreographyDiff) { d.Summary.TouchedFlows = 0 }, wantErr: "summary mismatch"},
	}

	for _, tc := range mutationCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			d := baseValid(t)
			tc.mutate(d)
			path := filepath.Join(t.TempDir(), "diff.json")
			if err := diff.WriteDiffFile(path, d); err != nil {
				t.Fatalf("WriteDiffFile: %v", err)
			}
			_, err := diff.ReadDiffFile(path)
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error = %q, want substring %q", err.Error(), tc.wantErr)
			}
		})
	}
}
