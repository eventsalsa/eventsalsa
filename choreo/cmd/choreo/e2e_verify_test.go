package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/choreo/spec"
)

func writeE2ESpecFixture(t *testing.T) (specDir, tracePath string) {
	t.Helper()

	tmp := t.TempDir()
	specDir = filepath.Join(tmp, "specs")
	orderingDir := filepath.Join(specDir, "ordering")
	if err := os.MkdirAll(orderingDir, 0o750); err != nil {
		t.Fatalf("mkdir orderingDir: %v", err)
	}

	orderingSrc := `context ordering {
  aggregate Order

  projection order_summaries {
    table "ordering.order_summaries"
    delivery inline
    operation "upsert"
    on OrderPlaced
  }

  event OrderPlaced v1 frozen {
    aggregate Order
    fields {
      order_id: string
    }
  }

  event OrderCanceled v1 {
    aggregate Order
  }

  command PlaceOrder {
    aggregate Order
    rejects "empty order"
    emits OrderPlaced
  }

  command CancelOrder {
    aggregate Order
    emits OrderCanceled
  }

  actor Customer {
    dispatches PlaceOrder
  }

  policy FulfillmentPolicy {
    on OrderPlaced {
      dispatches CancelOrder
    }
  }
}
`
	scenarioSrc := `scenario "happy-order" {
  step ordering.PlaceOrder by Customer
}
`
	if err := os.WriteFile(filepath.Join(orderingDir, "ordering.choreo"), []byte(orderingSrc), 0o600); err != nil {
		t.Fatalf("write ordering.choreo: %v", err)
	}
	if err := os.WriteFile(filepath.Join(orderingDir, "scenarios.choreo"), []byte(scenarioSrc), 0o600); err != nil {
		t.Fatalf("write scenarios.choreo: %v", err)
	}

	ws, diags, err := spec.LoadPath(specDir)
	if err != nil || len(diags) > 0 {
		t.Fatalf("LoadPath fixture: err=%v diags=%+v", err, diags)
	}
	snap, err := spec.CompileSnapshot(ws)
	if err != nil {
		t.Fatalf("CompileSnapshot fixture: %v", err)
	}
	tracePath = filepath.Join(tmp, "choreography-trace.json")
	if err := choreo.WriteSnapshotFile(tracePath, snap); err != nil {
		t.Fatalf("WriteSnapshotFile fixture: %v", err)
	}
	return specDir, tracePath
}

func TestCLI_E2ESpecVerifyAndRawCompilePipeline(t *testing.T) {
	t.Parallel()

	exampleSpecs, exampleTrace := writeE2ESpecFixture(t)

	// 1. Validate canonical formatting & strict linting on the multi-file fixture.
	var out bytes.Buffer
	if err := run([]string{"fmt", "-check", exampleSpecs}, &out); err != nil {
		t.Fatalf("fmt -check fixture specs failed: %v\n%s", err, out.String())
	}
	out.Reset()
	if err := run([]string{"lint", "-strict", exampleSpecs}, &out); err != nil {
		t.Fatalf("lint -strict fixture specs failed: %v\n%s", err, out.String())
	}

	// 2. Verify JSON report output matches the compiled choreography trace cleanly.
	out.Reset()
	if err := run([]string{"verify", "-json", "-spec", exampleSpecs, "-trace", exampleTrace}, &out); err != nil {
		t.Fatalf("verify -json fixture trace failed: %v\n%s", err, out.String())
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
	rec, recErr := choreo.NewRecorder()
	if recErr != nil {
		t.Fatalf("NewRecorder: %v", recErr)
	}
	for _, n := range liveSnap.Nodes {
		raw := choreo.RawNode{
			ID:           n.ID,
			ParentID:     n.ParentID,
			TraceID:      n.TraceID,
			Timestamp:    n.Timestamp,
			FlowKey:      n.FlowKey,
			Actor:        n.Actor,
			Actors:       slices.Clone(n.Actors),
			BC:           n.BC,
			Kind:         n.Kind,
			BoundaryRole: n.BoundaryRole,
			Name:         n.Name,
			Contract:     n.Contract,
			Mapping:      n.Mapping,
			ReadModel:    n.ReadModel,
			Operation:    n.Operation,
			Delivery:     n.Delivery,
			Outcome:      n.Outcome,
			Error:        n.Error,
			Metadata:     n.Metadata,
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

	exampleSpecs, exampleTrace := writeE2ESpecFixture(t)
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
				var cmdID, projID string
				for _, n := range s.Nodes {
					if cmdID == "" && n.Kind == choreo.KindCommand && n.BC == "ordering" && n.Name == "PlaceOrder" {
						cmdID = n.ID
					}
					if projID == "" && n.Kind == choreo.KindProjection && n.BC == "ordering" && n.Name == "order_summaries" {
						projID = n.ID
					}
				}
				if cmdID == "" || projID == "" {
					t.Fatalf("missing anchor nodes in trace (cmd=%q proj=%q)", cmdID, projID)
				}
				s.Edges = append(s.Edges, choreo.Edge{
					From:    cmdID,
					To:      projID,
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
					if s.Nodes[i].Kind == choreo.KindCommand && s.Nodes[i].Name == "PlaceOrder" && s.Nodes[i].ParentID == "" {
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

func TestCLI_VerifyDownstreamRejectionAndWrongBranch(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	specPath := filepath.Join(tmp, "payments.choreo")
	specSrc := `context payments {
  event ChargeRequested v1
  event PaymentCaptured v1
  event PaymentDeclined v1
  external Stripe
  command RequestCharge { emits ChargeRequested }
  command CollectPayment { emits PaymentCaptured, PaymentDeclined }
  actor Cashier { dispatches RequestCharge, CollectPayment }
  policy ChargePolicy {
    on ChargeRequested {
      calls Stripe via "Stripe Charge ACL"
    }
  }
}

scenario "stripe-declined" {
  step payments.RequestCharge by Cashier {
    payments.Stripe -> rejected
  }
}

scenario "capture-only" {
  step payments.CollectPayment by Cashier -> PaymentCaptured
}
`
	if err := os.WriteFile(specPath, []byte(specSrc), 0o600); err != nil {
		t.Fatalf("write spec: %v", err)
	}

	v1 := map[string]any{"eventVersion": 1}
	okSnap, err := choreo.Canonicalize([]choreo.RawNode{
		{ID: "c1", TraceID: "t1", FlowKey: "stripe-declined", Actor: "Cashier", BC: "payments", Kind: choreo.KindCommand, Name: "RequestCharge", Outcome: choreo.OutcomeSucceeded},
		{ID: "e1", ParentID: "c1", TraceID: "t1", FlowKey: "stripe-declined", BC: "payments", Kind: choreo.KindEvent, Name: "ChargeRequested", Outcome: choreo.OutcomeSucceeded, Metadata: v1},
		{ID: "p1", ParentID: "e1", TraceID: "t1", FlowKey: "stripe-declined", BC: "payments", Kind: choreo.KindPolicy, Name: "ChargePolicy", Outcome: choreo.OutcomeSucceeded},
		{ID: "oa1", ParentID: "p1", TraceID: "t1", FlowKey: "stripe-declined", BC: "payments", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryOutboundACL, Name: "Stripe Charge ACL", External: "Stripe", Outcome: choreo.OutcomeRejected, Error: "card declined"},
		{ID: "ext1", ParentID: "oa1", TraceID: "t1", FlowKey: "stripe-declined", BC: "", Kind: choreo.KindExternal, Name: "Stripe", Outcome: choreo.OutcomeRejected, Error: "card declined"},
		{ID: "c2", TraceID: "t2", FlowKey: "capture-only", Actor: "Cashier", BC: "payments", Kind: choreo.KindCommand, Name: "CollectPayment", Outcome: choreo.OutcomeSucceeded},
		{ID: "e2", ParentID: "c2", TraceID: "t2", FlowKey: "capture-only", BC: "payments", Kind: choreo.KindEvent, Name: "PaymentCaptured", Outcome: choreo.OutcomeSucceeded, Metadata: v1},
	})
	if err != nil {
		t.Fatalf("Canonicalize okSnap: %v", err)
	}
	okPath := filepath.Join(tmp, "ok.json")
	if wErr := choreo.WriteSnapshotFile(okPath, okSnap); wErr != nil {
		t.Fatalf("WriteSnapshotFile ok: %v", wErr)
	}
	var out bytes.Buffer
	if runErr := run([]string{"verify", "-spec", specPath, "-trace", okPath, "-allow-unexercised"}, &out); runErr != nil {
		t.Fatalf("expected verify pass for declared downstream rejection (#531), got %v\n%s", runErr, out.String())
	}

	wrongBranchSnap, err := choreo.Canonicalize([]choreo.RawNode{
		{ID: "c1", TraceID: "t1", FlowKey: "stripe-declined", Actor: "Cashier", BC: "payments", Kind: choreo.KindCommand, Name: "RequestCharge", Outcome: choreo.OutcomeSucceeded},
		{ID: "e1", ParentID: "c1", TraceID: "t1", FlowKey: "stripe-declined", BC: "payments", Kind: choreo.KindEvent, Name: "ChargeRequested", Outcome: choreo.OutcomeSucceeded, Metadata: v1},
		{ID: "p1", ParentID: "e1", TraceID: "t1", FlowKey: "stripe-declined", BC: "payments", Kind: choreo.KindPolicy, Name: "ChargePolicy", Outcome: choreo.OutcomeSucceeded},
		{ID: "oa1", ParentID: "p1", TraceID: "t1", FlowKey: "stripe-declined", BC: "payments", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryOutboundACL, Name: "Stripe Charge ACL", External: "Stripe", Outcome: choreo.OutcomeRejected},
		{ID: "ext1", ParentID: "oa1", TraceID: "t1", FlowKey: "stripe-declined", BC: "", Kind: choreo.KindExternal, Name: "Stripe", Outcome: choreo.OutcomeRejected},
		{ID: "c2", TraceID: "t2", FlowKey: "capture-only", Actor: "Cashier", BC: "payments", Kind: choreo.KindCommand, Name: "CollectPayment", Outcome: choreo.OutcomeSucceeded},
		{ID: "e2", ParentID: "c2", TraceID: "t2", FlowKey: "capture-only", BC: "payments", Kind: choreo.KindEvent, Name: "PaymentDeclined", Outcome: choreo.OutcomeSucceeded, Metadata: v1},
	})
	if err != nil {
		t.Fatalf("Canonicalize wrongBranchSnap: %v", err)
	}
	wrongPath := filepath.Join(tmp, "wrong.json")
	if wErr := choreo.WriteSnapshotFile(wrongPath, wrongBranchSnap); wErr != nil {
		t.Fatalf("WriteSnapshotFile wrong: %v", wErr)
	}
	out.Reset()
	if runErr := run([]string{"verify", "-json", "-spec", specPath, "-trace", wrongPath}, &out); runErr == nil || !strings.Contains(out.String(), "scenario-mismatch") || !strings.Contains(out.String(), "PaymentCaptured") {
		t.Fatalf("expected verify failure for wrong multi-emit branch (#315), err=%v out=%s", runErr, out.String())
	}
}
