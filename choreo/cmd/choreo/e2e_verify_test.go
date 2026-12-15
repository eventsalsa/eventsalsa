package main

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/choreo/spec"
)

func TestCLI_E2ESpecVerifyAndRawCompilePipeline(t *testing.T) {
	t.Parallel()

	exampleSpecs := filepath.Join("..", "..", "examples", "with-event-sourcing", "specs")
	exampleTrace := filepath.Join("..", "..", "examples", "with-event-sourcing", "artifacts", "choreography-trace.json")

	// 1. Validate canonical formatting & strict linting on the real multi-file example specs.
	var out bytes.Buffer
	if err := run([]string{"fmt", "-check", exampleSpecs}, &out); err != nil {
		t.Fatalf("fmt -check example specs failed: %v\n%s", err, out.String())
	}
	out.Reset()
	if err := run([]string{"lint", "-strict", exampleSpecs}, &out); err != nil {
		t.Fatalf("lint -strict example specs failed: %v\n%s", err, out.String())
	}

	// 2. Verify JSON report output matches the committed integration-test choreography trace cleanly.
	out.Reset()
	if err := run([]string{"verify", "-json", "-spec", exampleSpecs, "-trace", exampleTrace}, &out); err != nil {
		t.Fatalf("verify -json example trace failed: %v\n%s", err, out.String())
	}
	var report spec.VerifyReport
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatalf("unmarshal verify -json output: %v\nraw:\n%s", err, out.String())
	}
	if !report.OK || len(report.Mismatches) != 0 {
		t.Fatalf("expected clean E2E verification report, got %+v", report)
	}

	liveSnap, err := choreo.ReadSnapshotFile(exampleTrace)
	if err != nil {
		t.Fatalf("ReadSnapshotFile(%s): %v", exampleTrace, err)
	}

	// 3. Round-trip multi-process raw spans -> choreo compile -> choreo verify.
	rawDir := t.TempDir()
	rec := choreo.NewRecorder()
	for _, n := range liveSnap.Nodes {
		raw := choreo.RawNode{
			ID:            n.ID,
			ParentID:      n.ParentID,
			TraceID:       n.TraceID,
			Timestamp:     n.Timestamp,
			FlowKey:       n.FlowKey,
			Actor:         n.Actor,
			Actors:        slices.Clone(n.Actors),
			PublicCommand: n.PublicCommand,
			BC:            n.BC,
			Kind:          n.Kind,
			BoundaryRole:  n.BoundaryRole,
			Name:          n.Name,
			Contract:      n.Contract,
			Mapping:       n.Mapping,
			ReadModel:     n.ReadModel,
			Operation:     n.Operation,
			Delivery:      n.Delivery,
			Outcome:       n.Outcome,
			Error:         n.Error,
			Metadata:      n.Metadata,
		}
		rec.AppendRaw(raw)
	}
	if flushErr := rec.FlushRaw(rawDir); flushErr != nil {
		t.Fatalf("FlushRaw: %v", flushErr)
	}

	compiledPath := filepath.Join(t.TempDir(), "recompiled-trace.json")
	out.Reset()
	if err := run([]string{"compile", "-raw-dir", rawDir, "-output", compiledPath}, &out); err != nil {
		t.Fatalf("compile -raw-dir: %v\n%s", err, out.String())
	}
	out.Reset()
	if err := run([]string{"verify", "-spec", exampleSpecs, "-trace", compiledPath}, &out); err != nil {
		t.Fatalf("verify recompiled snapshot: %v\n%s", err, out.String())
	}

	// 4. Verify diff + check cleanly accept matching compiled trace and spec baseline.
	diffJSON := filepath.Join(t.TempDir(), "diff.json")
	diffMD := filepath.Join(t.TempDir(), "diff.md")
	out.Reset()
	if err := run([]string{
		"diff",
		"-base", exampleTrace,
		"-head", compiledPath,
		"-json-out", diffJSON,
		"-md-out", diffMD,
	}, &out); err != nil {
		t.Fatalf("diff matching traces failed: %v\n%s", err, out.String())
	}
	out.Reset()
	if err := run([]string{"check", "-diff", diffJSON, "-fail-on-removed-contracts"}, &out); err != nil {
		t.Fatalf("check matching diff failed: %v\n%s", err, out.String())
	}
}

func TestCLI_E2EVerifyDetectsSpecViolations(t *testing.T) {
	t.Parallel()

	exampleSpecs := filepath.Join("..", "..", "examples", "with-event-sourcing", "specs")
	exampleTrace := filepath.Join("..", "..", "examples", "with-event-sourcing", "artifacts", "choreography-trace.json")
	baseSnap, err := choreo.ReadSnapshotFile(exampleTrace)
	if err != nil {
		t.Fatalf("ReadSnapshotFile(%s): %v", exampleTrace, err)
	}

	cloneSnap := func() *choreo.Snapshot {
		cp := *baseSnap
		cp.Nodes = slices.Clone(baseSnap.Nodes)
		cp.Edges = slices.Clone(baseSnap.Edges)
		cp.Flows = slices.Clone(baseSnap.Flows)
		return &cp
	}

	cases := []struct {
		name     string
		wantKind string
		mutate   func(*choreo.Snapshot)
	}{
		{
			name:     "undeclared_node",
			wantKind: "undeclared-node",
			mutate: func(s *choreo.Snapshot) {
				s.Nodes = append(s.Nodes, choreo.Node{
					ID:      "rogue-pol-1",
					TraceID: s.Nodes[0].TraceID,
					FlowKey: s.Nodes[0].FlowKey,
					BC:      "ordering",
					Kind:    choreo.KindPolicy,
					Name:    "RoguePolicy",
				})
			},
		},
		{
			name:     "undeclared_edge",
			wantKind: "undeclared-edge",
			mutate: func(s *choreo.Snapshot) {
				var evtID, polID string
				for _, n := range s.Nodes {
					if evtID == "" && n.Kind == choreo.KindEvent && n.BC == "ordering" && n.Name == "OrderPlaced" {
						evtID = n.ID
					}
					if polID == "" && n.Kind == choreo.KindPolicy && n.BC == "ordering" && n.Name == "FulfillmentPolicy" {
						polID = n.ID
					}
				}
				if evtID == "" || polID == "" {
					t.Fatalf("missing anchor nodes in trace (evt=%q pol=%q)", evtID, polID)
				}
				s.Edges = append(s.Edges, choreo.Edge{
					From:    evtID,
					To:      polID,
					TraceID: s.Nodes[0].TraceID,
				})
			},
		},
		{
			name:     "missing_declared_policy",
			wantKind: "missing-node",
			mutate: func(s *choreo.Snapshot) {
				keptNodes := make([]choreo.Node, 0, len(s.Nodes))
				droppedIDs := make(map[string]bool)
				for _, n := range s.Nodes {
					if n.Kind == choreo.KindPolicy && n.Name == "FulfillmentPolicy" {
						droppedIDs[n.ID] = true
						continue
					}
					keptNodes = append(keptNodes, n)
				}
				keptEdges := make([]choreo.Edge, 0, len(s.Edges))
				for _, e := range s.Edges {
					if droppedIDs[e.From] || droppedIDs[e.To] {
						continue
					}
					keptEdges = append(keptEdges, e)
				}
				s.Nodes = keptNodes
				s.Edges = keptEdges
			},
		},
		{
			name:     "actor_mismatch",
			wantKind: "actor-mismatch",
			mutate: func(s *choreo.Snapshot) {
				for i := range s.Nodes {
					if s.Nodes[i].Kind == choreo.KindCommand && s.Nodes[i].Name == "PlaceOrder" && s.Nodes[i].PublicCommand {
						s.Nodes[i].Actor = "Intruder"
						s.Nodes[i].Actors = []string{"Intruder"}
						break
					}
				}
			},
		},
		{
			name:     "scenario_outcome_mismatch",
			wantKind: "scenario-mismatch",
			mutate: func(s *choreo.Snapshot) {
				for i := range s.Flows {
					if s.Flows[i].FlowKey == "happy-order" && s.Flows[i].Name == "PlaceOrder" {
						s.Flows[i].Outcome = choreo.OutcomeRejected
					}
				}
			},
		},
		{
			name:     "version_mismatch",
			wantKind: "version-mismatch",
			mutate: func(s *choreo.Snapshot) {
				for i := range s.Nodes {
					if s.Nodes[i].Kind == choreo.KindEvent && s.Nodes[i].Name == "OrderPlaced" {
						meta := map[string]any{"eventVersion": 99}
						s.Nodes[i].Metadata = meta
						break
					}
				}
			},
		},
		{
			name:     "delivery_mismatch",
			wantKind: "delivery-mismatch",
			mutate: func(s *choreo.Snapshot) {
				for i := range s.Nodes {
					if s.Nodes[i].Kind == choreo.KindProjection && s.Nodes[i].Delivery == choreo.DeliveryInline {
						s.Nodes[i].Delivery = choreo.DeliveryAsync
						break
					}
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			snap := cloneSnap()
			tc.mutate(snap)
			tracePath := filepath.Join(t.TempDir(), tc.name+".json")
			if wErr := choreo.WriteSnapshotFile(tracePath, snap); wErr != nil {
				t.Fatalf("WriteSnapshotFile: %v", wErr)
			}

			var out bytes.Buffer
			err := run([]string{"verify", "-json", "-spec", exampleSpecs, "-trace", tracePath}, &out)
			if err == nil {
				t.Fatalf("expected verify failure for %s (%s), got nil\n%s", tc.name, tc.wantKind, out.String())
			}
			var rep spec.VerifyReport
			if uErr := json.Unmarshal(out.Bytes(), &rep); uErr != nil {
				t.Fatalf("unmarshal verify -json output on failure: %v\nraw:\n%s", uErr, out.String())
			}
			if rep.OK || !strings.Contains(out.String(), tc.wantKind) {
				t.Fatalf("expected mismatch kind %q for %s, got %+v", tc.wantKind, tc.name, rep)
			}
		})
	}
}
