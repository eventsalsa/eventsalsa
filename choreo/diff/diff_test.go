package diff_test

import (
	"math"
	"path/filepath"
	"strings"
	"testing"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/choreo/diff"
	"eventsalsa.dev/choreo/spec"
)

func sampleSnapshot(t *testing.T, includeProjection, includeRemovedContract, alterMapping bool) *choreo.Snapshot {
	t.Helper()
	raw := []choreo.RawNode{
		{
			ID:      "cmd-1",
			TraceID: "t1",
			FlowKey: "place-order",
			BC:      "ordering",
			Kind:    choreo.KindCommand,
			Name:    "PlaceOrder",
			Outcome: choreo.OutcomeSucceeded,
		},
		{
			ID:       "evt-1",
			ParentID: "cmd-1",
			TraceID:  "t1",
			FlowKey:  "place-order",
			BC:       "ordering",
			Kind:     choreo.KindEvent,
			Name:     "OrderPlaced",
			Outcome:  choreo.OutcomeSucceeded,
		},
	}
	if includeProjection {
		raw = append(raw, choreo.RawNode{
			ID:        "proj-1",
			ParentID:  "evt-1",
			TraceID:   "t1",
			FlowKey:   "place-order",
			BC:        "ordering",
			Kind:      choreo.KindProjection,
			Name:      "OrderSummaryProjection",
			ReadModel: "ordering.order_summaries",
			Operation: "upsert",
			Outcome:   choreo.OutcomeSucceeded,
		})
	}
	if includeRemovedContract {
		raw = append(raw, choreo.RawNode{
			ID:           "bnd-legacy",
			ParentID:     "evt-1",
			TraceID:      "t1",
			FlowKey:      "place-order",
			BC:           "ordering",
			Kind:         choreo.KindBoundary,
			BoundaryRole: choreo.BoundaryIntegrationEvent,
			Contract:     "ordering.legacy.v0",
			Name:         "LegacyOrderPlaced",
			Outcome:      choreo.OutcomeSucceeded,
		})
	}
	mapping := "OrderPlaced -> CollectPayment"
	if alterMapping {
		mapping = "OrderPlaced -> CollectPayment + PriorityTier"
	}
	raw = append(raw, choreo.RawNode{
		ID:           "bnd-in",
		ParentID:     "evt-1",
		TraceID:      "t1",
		FlowKey:      "place-order",
		BC:           "payments",
		Kind:         choreo.KindBoundary,
		BoundaryRole: choreo.BoundaryInboundACL,
		Contract:     "ordering.integration.order_placed.v1",
		Mapping:      mapping,
		Name:         "PaymentOrderPlaced",
		Outcome:      choreo.OutcomeSucceeded,
	})

	snap, err := choreo.Canonicalize(raw)
	if err != nil {
		t.Fatalf("Canonicalize failed: %v", err)
	}
	return snap
}

func TestCompare_RetainsProjectionsAndComputesFieldDiffs(t *testing.T) {
	t.Parallel()

	base := sampleSnapshot(t, true, true, false)
	head := sampleSnapshot(t, true, false, true)

	d, err := diff.Compare(base, head, diff.WithRefs("main", "feat/choreo"))
	if err != nil {
		t.Fatalf("Compare failed: %v", err)
	}

	if d.Summary.RemovedNodes != 1 || d.Summary.RemovedContracts != 1 {
		t.Fatalf("unexpected removed counts: %+v", d.Summary)
	}
	if d.Summary.ChangedNodes != 1 {
		t.Fatalf("changedNodes = %d, want 1", d.Summary.ChangedNodes)
	}
	if d.Summary.TouchedFlows != 1 {
		t.Fatalf("touchedFlows = %d, want 1", d.Summary.TouchedFlows)
	}

	var sawCommand, sawProjection, sawRemoved, sawChanged bool
	for _, n := range d.Nodes {
		switch n.Kind {
		case choreo.KindCommand:
			if n.ParentID == "" {
				sawCommand = true
			}
		case choreo.KindProjection:
			sawProjection = true
		case choreo.KindBoundary:
			if n.Status == diff.StatusRemoved && n.Contract == "ordering.legacy.v0" {
				sawRemoved = true
			}
			if n.Status == diff.StatusChanged && len(n.ChangedFields) == 1 && n.ChangedFields[0].Field == "mapping" {
				sawChanged = true
			}
		case choreo.KindEvent, choreo.KindPolicy, choreo.KindExternal:
		}
	}
	if !sawCommand || !sawProjection {
		t.Fatalf("diff must retain command (%v) and projection (%v) nodes", sawCommand, sawProjection)
	}
	if !sawRemoved || !sawChanged {
		t.Fatalf("expected removed (%v) and changed (%v) boundaries", sawRemoved, sawChanged)
	}

	md, err := diff.RenderMarkdown(d)
	if err != nil {
		t.Fatalf("RenderMarkdown: %v", err)
	}
	for _, want := range []string{"## Choreography Diff Summary", "feat/choreo", "ordering.legacy.v0", "PriorityTier", "flowchart LR"} {
		if !strings.Contains(md, want) {
			t.Fatalf("markdown missing %q:\n%s", want, md)
		}
	}

	if err := diff.Check(d, diff.CheckConfig{FailOnRemovedContracts: true}); err == nil {
		t.Fatal("expected Check to fail on removed contract")
	}

	outPath := filepath.Join(t.TempDir(), "diff.json")
	if err := diff.WriteDiffFile(outPath, d); err != nil {
		t.Fatalf("WriteDiffFile failed: %v", err)
	}
	loaded, err := diff.ReadDiffFile(outPath)
	if err != nil {
		t.Fatalf("ReadDiffFile failed: %v", err)
	}
	if loaded.Summary.RemovedContracts != 1 {
		t.Fatalf("reloaded RemovedContracts = %d, want 1", loaded.Summary.RemovedContracts)
	}
}

func TestCompare_DetectsSurgicalActorChanges(t *testing.T) {
	t.Parallel()

	makeSnap := func(actor string) *choreo.Snapshot {
		snap, err := choreo.Canonicalize([]choreo.RawNode{
			{
				ID:      "cmd-1",
				TraceID: "t1",
				FlowKey: "cancel",
				Actor:   actor,
				BC:      "ordering",
				Kind:    choreo.KindCommand,
				Name:    "CancelOrder",
				Outcome: choreo.OutcomeSucceeded,
			},
			{
				ID:       "evt-1",
				ParentID: "cmd-1",
				TraceID:  "t1",
				FlowKey:  "cancel",
				BC:       "ordering",
				Kind:     choreo.KindEvent,
				Name:     "OrderCanceled",
				Outcome:  choreo.OutcomeSucceeded,
			},
		})
		if err != nil {
			t.Fatalf("Canonicalize: %v", err)
		}
		return snap
	}

	d, err := diff.Compare(makeSnap("Customer"), makeSnap("SupportAgent"))
	if err != nil {
		t.Fatalf("Compare: %v", err)
	}
	if d.Summary.AddedNodes != 0 || d.Summary.RemovedNodes != 0 || d.Summary.ChangedNodes != 1 || d.Summary.TouchedFlows != 1 {
		t.Fatalf("expected surgical 1-node actor change, got summary %+v", d.Summary)
	}
	var matched bool
	for _, n := range d.Nodes {
		if n.Name == "CancelOrder" && n.Status == diff.StatusChanged &&
			len(n.ChangedFields) == 1 && n.ChangedFields[0].Field == "actor" &&
			n.ChangedFields[0].Before == "Customer" && n.ChangedFields[0].After == "SupportAgent" {
			matched = true
		}
	}
	if !matched {
		t.Fatalf("missing expected actor FieldChange in %+v", d.Nodes)
	}
}

func TestCompare_DetectsDeliveryChangesWithPolicyNodes(t *testing.T) {
	t.Parallel()

	makeSnap := func(delivery string) *choreo.Snapshot {
		return &choreo.Snapshot{
			Nodes: []choreo.Node{
				{ID: "cmd-1", TraceID: "t1", FlowKey: "f", BC: "ordering", Kind: choreo.KindCommand, Name: "PlaceOrder"},
				{ID: "evt-1", ParentID: "cmd-1", TraceID: "t1", FlowKey: "f", BC: "ordering", Kind: choreo.KindEvent, Name: "OrderPlaced"},
				{ID: "proj-1", ParentID: "evt-1", TraceID: "t1", FlowKey: "f", BC: "ordering", Kind: choreo.KindProjection, Name: "OrderSummary", Delivery: delivery},
				{ID: "pol-1", ParentID: "evt-1", TraceID: "t1", FlowKey: "f", BC: "ordering", Kind: choreo.KindPolicy, Name: "WebhookPolicy"},
			},
			Edges: []choreo.Edge{
				{From: "cmd-1", To: "evt-1"},
				{From: "evt-1", To: "proj-1"},
				{From: "evt-1", To: "pol-1"},
			},
			Flows: []choreo.Flow{
				{TraceID: "t1", AnchorNodeID: "cmd-1", FlowKey: "f", BC: "ordering", Kind: choreo.KindCommand, Name: "PlaceOrder"},
			},
		}
	}

	d, err := diff.Compare(makeSnap(choreo.DeliveryInline), makeSnap(choreo.DeliveryAsync))
	if err != nil {
		t.Fatalf("Compare: %v", err)
	}
	if d.Summary.ChangedNodes != 1 {
		t.Fatalf("ChangedNodes = %d, want 1", d.Summary.ChangedNodes)
	}
	var sawDelivery bool
	for _, n := range d.Nodes {
		for _, fc := range n.ChangedFields {
			if fc.Field == "delivery" && fc.Before == "inline" && fc.After == "async" {
				sawDelivery = true
			}
		}
	}
	if !sawDelivery {
		t.Fatalf("missing expected delivery change in %+v", d.Nodes)
	}
}

func TestCompare_IgnoresVolatileMetadataAndRetainsMigratedContracts(t *testing.T) {
	t.Parallel()

	snapWith := func(cmdID, streamID, v1FlowContract, extraLegacyFlowContract string, ver int) *choreo.Snapshot {
		raw := []choreo.RawNode{
			{
				ID:       "cmd-1",
				TraceID:  "t1",
				FlowKey:  "primary",
				BC:       "expense",
				Kind:     choreo.KindCommand,
				Name:     "ApproveExpense",
				Metadata: map[string]any{"commandId": cmdID},
				Outcome:  choreo.OutcomeSucceeded,
			},
			{
				ID:       "evt-1",
				ParentID: "cmd-1",
				TraceID:  "t1",
				FlowKey:  "primary",
				BC:       "expense",
				Kind:     choreo.KindEvent,
				Name:     "ExpenseApproved",
				Metadata: map[string]any{"streamID": streamID, "eventVersion": ver},
				Outcome:  choreo.OutcomeSucceeded,
			},
			{
				ID:           "bnd-1",
				ParentID:     "evt-1",
				TraceID:      "t1",
				FlowKey:      "primary",
				BC:           "expense",
				Kind:         choreo.KindBoundary,
				BoundaryRole: choreo.BoundaryIntegrationEvent,
				Contract:     v1FlowContract,
				Name:         "ExpenseApprovedContract",
				Outcome:      choreo.OutcomeSucceeded,
			},
		}
		if extraLegacyFlowContract != "" {
			raw = append(raw,
				choreo.RawNode{
					ID:       "cmd-legacy",
					TraceID:  "t2",
					FlowKey:  "legacy-v1",
					BC:       "expense",
					Kind:     choreo.KindCommand,
					Name:     "ApproveExpense",
					Metadata: map[string]any{"commandId": "legacy-" + cmdID},
					Outcome:  choreo.OutcomeSucceeded,
				},
				choreo.RawNode{
					ID:           "bnd-legacy",
					ParentID:     "cmd-legacy",
					TraceID:      "t2",
					FlowKey:      "legacy-v1",
					BC:           "expense",
					Kind:         choreo.KindBoundary,
					BoundaryRole: choreo.BoundaryIntegrationEvent,
					Contract:     extraLegacyFlowContract,
					Name:         "ExpenseApprovedContract",
					Outcome:      choreo.OutcomeSucceeded,
				},
			)
		}
		snap, err := choreo.Canonicalize(raw)
		if err != nil {
			t.Fatalf("Canonicalize: %v", err)
		}
		return snap
	}

	// Same structure with different volatile commandId/streamID must report zero changes.
	base := snapWith("cmd-run-1", "stream-run-1", "expense.integration.expense_approved.v1", "", 1)
	sameRun := snapWith("cmd-run-2", "stream-run-2", "expense.integration.expense_approved.v1", "", 1)
	noDiff, err := diff.Compare(base, sameRun)
	if err != nil {
		t.Fatalf("Compare identical runs: %v", err)
	}
	if noDiff.Summary.ChangedNodes != 0 || noDiff.Summary.TouchedFlows != 0 {
		t.Fatalf("expected zero changes across fresh volatile IDs, got summary %+v", noDiff.Summary)
	}

	// Semantic metadata difference (eventVersion) still triggers StatusChanged.
	verHead := snapWith("cmd-run-2", "stream-run-2", "expense.integration.expense_approved.v1", "", 2)
	verDiff, err := diff.Compare(base, verHead)
	if err != nil {
		t.Fatalf("Compare semantic metadata: %v", err)
	}
	if verDiff.Summary.ChangedNodes != 1 || verDiff.Summary.TouchedFlows != 1 {
		t.Fatalf("expected 1 semantic metadata change, got %+v", verDiff.Summary)
	}

	// Switching primary flow from v1 -> v2 while legacy-v1 keeps emitting v1 must not fail -fail-on-removed-contracts.
	evolvedHead := snapWith("cmd-run-2", "stream-run-2", "expense.integration.expense_approved.v2", "expense.integration.expense_approved.v1", 2)
	evolvedDiff, err := diff.Compare(base, evolvedHead)
	if err != nil {
		t.Fatalf("Compare evolved head: %v", err)
	}
	if evolvedDiff.Summary.RemovedContracts != 0 {
		t.Fatalf("expected RemovedContracts = 0 when contract survives in another flow, got %+v", evolvedDiff.Summary)
	}
	if err := diff.Check(evolvedDiff, diff.CheckConfig{FailOnRemovedContracts: true}); err != nil {
		t.Fatalf("expected FailOnRemovedContracts to pass when v1 contract remains active in head: %v", err)
	}
}

func TestCompare_ExternalSystemsDoNotTriggerRemovedContracts(t *testing.T) {
	t.Parallel()

	base, err := choreo.Canonicalize([]choreo.RawNode{
		{ID: "c1", TraceID: "t1", FlowKey: "pay", BC: "payments", Kind: choreo.KindCommand, Name: "Authorize", Outcome: choreo.OutcomeSucceeded},
		{ID: "e1", ParentID: "c1", TraceID: "t1", FlowKey: "pay", BC: "payments", Kind: choreo.KindEvent, Name: "Authorized", Outcome: choreo.OutcomeSucceeded},
		{ID: "p1", ParentID: "e1", TraceID: "t1", FlowKey: "pay", BC: "payments", Kind: choreo.KindPolicy, Name: "GatewayPolicy", Outcome: choreo.OutcomeSucceeded},
		{ID: "a1", ParentID: "p1", TraceID: "t1", FlowKey: "pay", BC: "payments", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryOutboundACL, Name: "SendGrid ACL", External: "SendGrid", Outcome: choreo.OutcomeSucceeded},
		{ID: "x1", ParentID: "a1", TraceID: "t1", FlowKey: "pay", BC: "", Kind: choreo.KindExternal, Name: "SendGrid", Outcome: choreo.OutcomeSucceeded},
	})
	if err != nil {
		t.Fatalf("Canonicalize base: %v", err)
	}

	head, err := choreo.Canonicalize([]choreo.RawNode{
		{ID: "c1", TraceID: "t1", FlowKey: "pay", BC: "payments", Kind: choreo.KindCommand, Name: "Authorize", Outcome: choreo.OutcomeSucceeded},
		{ID: "e1", ParentID: "c1", TraceID: "t1", FlowKey: "pay", BC: "payments", Kind: choreo.KindEvent, Name: "Authorized", Outcome: choreo.OutcomeSucceeded},
		{ID: "p1", ParentID: "e1", TraceID: "t1", FlowKey: "pay", BC: "payments", Kind: choreo.KindPolicy, Name: "GatewayPolicy", Outcome: choreo.OutcomeSucceeded},
		{ID: "a2", ParentID: "p1", TraceID: "t1", FlowKey: "pay", BC: "payments", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryOutboundACL, Name: "Postmark ACL", External: "Postmark", Outcome: choreo.OutcomeSucceeded},
		{ID: "x2", ParentID: "a2", TraceID: "t1", FlowKey: "pay", BC: "", Kind: choreo.KindExternal, Name: "Postmark", Outcome: choreo.OutcomeSucceeded},
	})
	if err != nil {
		t.Fatalf("Canonicalize head: %v", err)
	}

	d, err := diff.Compare(base, head)
	if err != nil {
		t.Fatalf("Compare: %v", err)
	}
	if d.Summary.AddedNodes != 2 || d.Summary.RemovedNodes != 2 {
		t.Fatalf("expected 2 added and 2 removed external/ACL nodes, got %+v", d.Summary)
	}
	if d.Summary.ChangedContracts != 0 || d.Summary.RemovedContracts != 0 {
		t.Fatalf("swapping external gateways must not count as removed/changed published contracts, got %+v", d.Summary)
	}
	if err := diff.Check(d, diff.CheckConfig{FailOnRemovedContracts: true}); err != nil {
		t.Fatalf("FailOnRemovedContracts failed unexpectedly on external gateway swap: %v", err)
	}
	md, err := diff.RenderMarkdown(d)
	if err != nil {
		t.Fatalf("RenderMarkdown: %v", err)
	}
	if !strings.Contains(md, "SendGrid") || !strings.Contains(md, "Postmark") {
		t.Fatalf("markdown diff missing external gateway details:\n%s", md)
	}
}

func TestCompare_ContractCountsDeduplicatedAndDeprecatedAllowed(t *testing.T) {
	t.Parallel()

	base, err := choreo.Canonicalize([]choreo.RawNode{
		{ID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindCommand, Name: "Place", Outcome: choreo.OutcomeSucceeded},
		{ID: "e1", ParentID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindEvent, Name: "Placed", Outcome: choreo.OutcomeSucceeded},
		{ID: "o1", ParentID: "e1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryOutboundACL, Name: "Out", Contract: "ordering.integration.placed.v1", Outcome: choreo.OutcomeSucceeded},
		{ID: "i1", ParentID: "o1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryIntegrationEvent, Name: "Placed v1", Contract: "ordering.integration.placed.v1", Outcome: choreo.OutcomeSucceeded},
		{ID: "a1", ParentID: "i1", TraceID: "t1", FlowKey: "f1", BC: "billing", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryInboundACL, Name: "In", Contract: "ordering.integration.placed.v1", Outcome: choreo.OutcomeSucceeded},
	})
	if err != nil {
		t.Fatalf("Canonicalize base: %v", err)
	}

	// Adding a second flow that references the exact same unchanged contract must report 0 changed contracts.
	headAddedFlow, err := choreo.Canonicalize([]choreo.RawNode{
		{ID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindCommand, Name: "Place", Outcome: choreo.OutcomeSucceeded},
		{ID: "e1", ParentID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindEvent, Name: "Placed", Outcome: choreo.OutcomeSucceeded},
		{ID: "o1", ParentID: "e1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryOutboundACL, Name: "Out", Contract: "ordering.integration.placed.v1", Outcome: choreo.OutcomeSucceeded},
		{ID: "i1", ParentID: "o1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryIntegrationEvent, Name: "Placed v1", Contract: "ordering.integration.placed.v1", Outcome: choreo.OutcomeSucceeded},
		{ID: "a1", ParentID: "i1", TraceID: "t1", FlowKey: "f1", BC: "billing", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryInboundACL, Name: "In", Contract: "ordering.integration.placed.v1", Outcome: choreo.OutcomeSucceeded},
		{ID: "c2", TraceID: "t2", FlowKey: "f2", BC: "ordering", Kind: choreo.KindCommand, Name: "RetryPlace", Outcome: choreo.OutcomeSucceeded},
		{ID: "e2", ParentID: "c2", TraceID: "t2", FlowKey: "f2", BC: "ordering", Kind: choreo.KindEvent, Name: "Placed", Outcome: choreo.OutcomeSucceeded},
		{ID: "o2", ParentID: "e2", TraceID: "t2", FlowKey: "f2", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryOutboundACL, Name: "Out", Contract: "ordering.integration.placed.v1", Outcome: choreo.OutcomeSucceeded},
		{ID: "i2", ParentID: "o2", TraceID: "t2", FlowKey: "f2", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryIntegrationEvent, Name: "Placed v1", Contract: "ordering.integration.placed.v1", Outcome: choreo.OutcomeSucceeded},
		{ID: "a2", ParentID: "i2", TraceID: "t2", FlowKey: "f2", BC: "billing", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryInboundACL, Name: "In", Contract: "ordering.integration.placed.v1", Outcome: choreo.OutcomeSucceeded},
	})
	if err != nil {
		t.Fatalf("Canonicalize headAddedFlow: %v", err)
	}
	dAdded, err := diff.Compare(base, headAddedFlow)
	if err != nil {
		t.Fatalf("Compare added flow: %v", err)
	}
	if dAdded.Summary.ChangedContracts != 0 || dAdded.Summary.RemovedContracts != 0 {
		t.Fatalf("unchanged contract in new flow must not inflate contract counts: %+v", dAdded.Summary)
	}

	// Removing one contract across all 3 boundary roles counts as 1 changed / 1 removed,
	// and Check skips it when explicitly listed in DeprecatedContracts.
	headRemoved, err := choreo.Canonicalize([]choreo.RawNode{
		{ID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindCommand, Name: "Place", Outcome: choreo.OutcomeSucceeded},
		{ID: "e1", ParentID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindEvent, Name: "Placed", Outcome: choreo.OutcomeSucceeded},
	})
	if err != nil {
		t.Fatalf("Canonicalize headRemoved: %v", err)
	}
	dRemoved, err := diff.Compare(base, headRemoved)
	if err != nil {
		t.Fatalf("Compare removed: %v", err)
	}
	if dRemoved.Summary.ChangedContracts != 1 || dRemoved.Summary.RemovedContracts != 1 {
		t.Fatalf("expected 1 changed / 1 removed unique contract, got %+v", dRemoved.Summary)
	}
	if err := diff.Check(dRemoved, diff.CheckConfig{FailOnRemovedContracts: true}); err == nil {
		t.Fatal("expected Check to fail without DeprecatedContracts")
	}
	if err := diff.Check(dRemoved, diff.CheckConfig{
		FailOnRemovedContracts: true,
		DeprecatedContracts:    map[string]bool{"ordering.integration.placed.v1": true},
	}); err != nil {
		t.Fatalf("expected Check to allow deprecated contract tombstone, got %v", err)
	}
	if err := diff.Check(dRemoved, diff.CheckConfig{
		FailOnRemovedNodes:  true,
		DeprecatedContracts: map[string]bool{"ordering.integration.placed.v1": true},
	}); err == nil {
		t.Fatal("expected FailOnRemovedNodes to still fail even when removed contract is deprecated")
	}
}

func TestCompare_ContractDedupAndCheckMatrix(t *testing.T) {
	t.Parallel()

	placedNodes := []choreo.RawNode{
		{ID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindCommand, Name: "Place", Outcome: choreo.OutcomeSucceeded},
		{ID: "e1", ParentID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindEvent, Name: "Placed", Outcome: choreo.OutcomeSucceeded},
		{ID: "o1", ParentID: "e1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryOutboundACL, Name: "Out", Contract: "ordering.integration.placed.v1", Outcome: choreo.OutcomeSucceeded},
		{ID: "i1", ParentID: "o1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryIntegrationEvent, Name: "Placed v1", Contract: "ordering.integration.placed.v1", Outcome: choreo.OutcomeSucceeded},
		{ID: "a1", ParentID: "i1", TraceID: "t1", FlowKey: "f1", BC: "billing", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryInboundACL, Name: "In", Contract: "ordering.integration.placed.v1", Outcome: choreo.OutcomeSucceeded},
	}

	t.Run("brand new contract across 3 roles counts as 1 changed", func(t *testing.T) {
		t.Parallel()
		base, err := choreo.Canonicalize(placedNodes[:2])
		if err != nil {
			t.Fatalf("Canonicalize base: %v", err)
		}
		head, err := choreo.Canonicalize(placedNodes)
		if err != nil {
			t.Fatalf("Canonicalize head: %v", err)
		}
		d, err := diff.Compare(base, head)
		if err != nil {
			t.Fatalf("Compare: %v", err)
		}
		if d.Summary.ChangedContracts != 1 || d.Summary.RemovedContracts != 0 {
			t.Fatalf("got %+v, want 1 changed / 0 removed", d.Summary)
		}
	})

	t.Run("removing contract from one flow when another keeps all roles counts as 0", func(t *testing.T) {
		t.Parallel()
		bothFlows := append([]choreo.RawNode(nil), placedNodes...)
		bothFlows = append(bothFlows,
			choreo.RawNode{ID: "c2", TraceID: "t2", FlowKey: "f2", BC: "ordering", Kind: choreo.KindCommand, Name: "RetryPlace", Outcome: choreo.OutcomeSucceeded},
			choreo.RawNode{ID: "e2", ParentID: "c2", TraceID: "t2", FlowKey: "f2", BC: "ordering", Kind: choreo.KindEvent, Name: "Placed", Outcome: choreo.OutcomeSucceeded},
			choreo.RawNode{ID: "o2", ParentID: "e2", TraceID: "t2", FlowKey: "f2", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryOutboundACL, Name: "Out", Contract: "ordering.integration.placed.v1", Outcome: choreo.OutcomeSucceeded},
			choreo.RawNode{ID: "i2", ParentID: "o2", TraceID: "t2", FlowKey: "f2", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryIntegrationEvent, Name: "Placed v1", Contract: "ordering.integration.placed.v1", Outcome: choreo.OutcomeSucceeded},
			choreo.RawNode{ID: "a2", ParentID: "i2", TraceID: "t2", FlowKey: "f2", BC: "billing", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryInboundACL, Name: "In", Contract: "ordering.integration.placed.v1", Outcome: choreo.OutcomeSucceeded},
		)
		base, err := choreo.Canonicalize(bothFlows)
		if err != nil {
			t.Fatalf("Canonicalize base: %v", err)
		}
		head, err := choreo.Canonicalize(placedNodes)
		if err != nil {
			t.Fatalf("Canonicalize head: %v", err)
		}
		d, err := diff.Compare(base, head)
		if err != nil {
			t.Fatalf("Compare: %v", err)
		}
		if d.Summary.ChangedContracts != 0 || d.Summary.RemovedContracts != 0 {
			t.Fatalf("got %+v, want 0 changed / 0 removed", d.Summary)
		}
	})

	t.Run("removing single boundary role counts as 1 removed", func(t *testing.T) {
		t.Parallel()
		base, err := choreo.Canonicalize(placedNodes)
		if err != nil {
			t.Fatalf("Canonicalize base: %v", err)
		}
		head, err := choreo.Canonicalize(placedNodes[:4]) // drop InboundACL only
		if err != nil {
			t.Fatalf("Canonicalize head: %v", err)
		}
		d, err := diff.Compare(base, head)
		if err != nil {
			t.Fatalf("Compare: %v", err)
		}
		if d.Summary.ChangedContracts != 1 || d.Summary.RemovedContracts != 1 {
			t.Fatalf("got %+v, want 1 changed / 1 removed", d.Summary)
		}
	})

	t.Run("removing two distinct contracts across roles counts as 2", func(t *testing.T) {
		t.Parallel()
		baseNodes := append([]choreo.RawNode(nil), placedNodes...)
		baseNodes = append(baseNodes,
			choreo.RawNode{ID: "o2", ParentID: "e1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryOutboundACL, Name: "Out2", Contract: "ordering.integration.second.v1", Outcome: choreo.OutcomeSucceeded},
			choreo.RawNode{ID: "i2", ParentID: "o2", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryIntegrationEvent, Name: "Second v1", Contract: "ordering.integration.second.v1", Outcome: choreo.OutcomeSucceeded},
		)
		base, err := choreo.Canonicalize(baseNodes)
		if err != nil {
			t.Fatalf("Canonicalize base: %v", err)
		}
		head, err := choreo.Canonicalize(placedNodes[:2])
		if err != nil {
			t.Fatalf("Canonicalize head: %v", err)
		}
		d, err := diff.Compare(base, head)
		if err != nil {
			t.Fatalf("Compare: %v", err)
		}
		if d.Summary.ChangedContracts != 2 || d.Summary.RemovedContracts != 2 {
			t.Fatalf("got %+v, want 2 changed / 2 removed", d.Summary)
		}
		// Partial deprecation fails naming only the non-deprecated contract.
		err = diff.Check(d, diff.CheckConfig{
			FailOnRemovedContracts: true,
			DeprecatedContracts:    map[string]bool{"ordering.integration.placed.v1": true},
		})
		if err == nil {
			t.Fatal("expected Check to fail on active second.v1")
		}
		if !strings.Contains(err.Error(), "ordering.integration.second.v1") || strings.Contains(err.Error(), "ordering.integration.placed.v1") {
			t.Fatalf("expected error naming only second.v1, got %v", err)
		}
	})

	t.Run("blank contract ID is not suppressed by empty key in DeprecatedContracts", func(t *testing.T) {
		t.Parallel()
		base, err := choreo.Canonicalize([]choreo.RawNode{
			{ID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindCommand, Name: "Place", Outcome: choreo.OutcomeSucceeded},
			{ID: "b1", ParentID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryIntegrationEvent, Name: "Nameless", Contract: "", Outcome: choreo.OutcomeSucceeded},
		})
		if err != nil {
			t.Fatalf("Canonicalize base: %v", err)
		}
		head, err := choreo.Canonicalize([]choreo.RawNode{
			{ID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindCommand, Name: "Place", Outcome: choreo.OutcomeSucceeded},
		})
		if err != nil {
			t.Fatalf("Canonicalize head: %v", err)
		}
		d, err := diff.Compare(base, head)
		if err != nil {
			t.Fatalf("Compare: %v", err)
		}
		if err := diff.Check(d, diff.CheckConfig{
			FailOnRemovedContracts: true,
			DeprecatedContracts:    map[string]bool{"": true},
		}); err == nil {
			t.Fatal("expected blank contract ID not to be suppressed by empty DeprecatedContracts key")
		}
	})

	t.Run("whitespace-padded removed contract matches trimmed DeprecatedContracts entry", func(t *testing.T) {
		t.Parallel()
		base, err := choreo.Canonicalize([]choreo.RawNode{
			{ID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindCommand, Name: "Place", Outcome: choreo.OutcomeSucceeded},
			{ID: "b1", ParentID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryIntegrationEvent, Name: "Padded", Contract: "  ordering.integration.legacy.v1  ", Outcome: choreo.OutcomeSucceeded},
		})
		if err != nil {
			t.Fatalf("Canonicalize base: %v", err)
		}
		head, err := choreo.Canonicalize([]choreo.RawNode{
			{ID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindCommand, Name: "Place", Outcome: choreo.OutcomeSucceeded},
		})
		if err != nil {
			t.Fatalf("Canonicalize head: %v", err)
		}
		d, err := diff.Compare(base, head)
		if err != nil {
			t.Fatalf("Compare: %v", err)
		}
		if err := diff.Check(d, diff.CheckConfig{
			FailOnRemovedContracts: true,
			DeprecatedContracts:    map[string]bool{"ordering.integration.legacy.v1": true},
		}); err != nil {
			t.Fatalf("expected trimmed contract ID to match DeprecatedContracts, got %v", err)
		}
	})

	t.Run("contract version bump plus second added role counts as 2 changed and 1 removed", func(t *testing.T) {
		t.Parallel()
		base, err := choreo.Canonicalize([]choreo.RawNode{
			{ID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindCommand, Name: "Place", Outcome: choreo.OutcomeSucceeded},
			{ID: "b1", ParentID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryIntegrationEvent, Name: "Placed", Contract: "ordering.integration.placed.v1", Outcome: choreo.OutcomeSucceeded},
		})
		if err != nil {
			t.Fatalf("Canonicalize base: %v", err)
		}
		head, err := choreo.Canonicalize([]choreo.RawNode{
			{ID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindCommand, Name: "Place", Outcome: choreo.OutcomeSucceeded},
			{ID: "b1", ParentID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryIntegrationEvent, Name: "Placed", Contract: "ordering.integration.placed.v2", Outcome: choreo.OutcomeSucceeded},
			{ID: "o1", ParentID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryOutboundACL, Name: "Out", Contract: "ordering.integration.placed.v2", Outcome: choreo.OutcomeSucceeded},
		})
		if err != nil {
			t.Fatalf("Canonicalize head: %v", err)
		}
		d, err := diff.Compare(base, head)
		if err != nil {
			t.Fatalf("Compare: %v", err)
		}
		// v1 removed (1) + v2 added across 2 boundary roles deduplicated to (1).
		if d.Summary.ChangedContracts != 2 || d.Summary.RemovedContracts != 1 {
			t.Fatalf("got %+v, want ChangedContracts=2 RemovedContracts=1", d.Summary)
		}
	})

	t.Run("in-place mapping change plus duplicate existing contract node counts as 1 changed", func(t *testing.T) {
		t.Parallel()
		base, err := choreo.Canonicalize([]choreo.RawNode{
			{ID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindCommand, Name: "Place", Outcome: choreo.OutcomeSucceeded},
			{ID: "b1", ParentID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryIntegrationEvent, Name: "Placed", Contract: "ordering.integration.placed.v1", Mapping: "v1-map", Outcome: choreo.OutcomeSucceeded},
		})
		if err != nil {
			t.Fatalf("Canonicalize base: %v", err)
		}
		head, err := choreo.Canonicalize([]choreo.RawNode{
			{ID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindCommand, Name: "Place", Outcome: choreo.OutcomeSucceeded},
			{ID: "b1", ParentID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryIntegrationEvent, Name: "Placed", Contract: "ordering.integration.placed.v1", Mapping: "v2-map", Outcome: choreo.OutcomeSucceeded},
			{ID: "o1", ParentID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryOutboundACL, Name: "Out", Contract: "ordering.integration.placed.v1", Outcome: choreo.OutcomeSucceeded},
		})
		if err != nil {
			t.Fatalf("Canonicalize head: %v", err)
		}
		d, err := diff.Compare(base, head)
		if err != nil {
			t.Fatalf("Compare: %v", err)
		}
		if d.Summary.ChangedContracts != 1 || d.Summary.RemovedContracts != 0 {
			t.Fatalf("got %+v, want ChangedContracts=1 RemovedContracts=0", d.Summary)
		}
	})

	t.Run("reordering rejected probes yields zero diff changes", func(t *testing.T) {
		t.Parallel()
		a := choreo.RawNode{ID: "a", TraceID: "t1", FlowKey: "rejects", BC: "ordering", Kind: choreo.KindCommand, Name: "PlaceOrder", Outcome: choreo.OutcomeRejected, Error: "alpha"}
		b := choreo.RawNode{ID: "b", TraceID: "t2", FlowKey: "rejects", BC: "ordering", Kind: choreo.KindCommand, Name: "PlaceOrder", Outcome: choreo.OutcomeRejected, Error: "zeta"}
		base, err := choreo.Canonicalize([]choreo.RawNode{a, b})
		if err != nil {
			t.Fatalf("Canonicalize base: %v", err)
		}
		head, err := choreo.Canonicalize([]choreo.RawNode{b, a})
		if err != nil {
			t.Fatalf("Canonicalize head: %v", err)
		}
		d, err := diff.Compare(base, head)
		if err != nil {
			t.Fatalf("Compare: %v", err)
		}
		if d.Summary.AddedNodes != 0 || d.Summary.RemovedNodes != 0 || d.Summary.ChangedNodes != 0 {
			t.Fatalf("reordering rejected probes produced diff noise: %+v", d.Summary)
		}
	})

	t.Run("WithStructural ignores metadata, mapping, and error but catches real drift", func(t *testing.T) {
		t.Parallel()
		base, err := choreo.Canonicalize([]choreo.RawNode{
			{ID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindCommand, Name: "Place", Outcome: choreo.OutcomeRejected, Error: ""},
			{ID: "e1", ParentID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindEvent, Name: "Placed", Outcome: choreo.OutcomeSucceeded},
			{ID: "b1", ParentID: "e1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryOutboundACL, Name: "Out", Contract: "ordering.integration.placed.v1", Mapping: "domain.Placed -> placed.v1", Outcome: choreo.OutcomeSucceeded},
			{ID: "p1", ParentID: "e1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindProjection, Name: "order_summaries", ReadModel: "ordering.order_summaries", Operation: "upsert", Delivery: choreo.DeliveryInline, Outcome: choreo.OutcomeSucceeded},
		})
		if err != nil {
			t.Fatalf("Canonicalize base: %v", err)
		}
		head, err := choreo.Canonicalize([]choreo.RawNode{
			{ID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindCommand, Name: "Place", Outcome: choreo.OutcomeRejected, Error: "ordering: empty order"},
			{ID: "e1", ParentID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindEvent, Name: "Placed", Metadata: map[string]any{"eventVersion": 1, "streamVersion": 3}, Outcome: choreo.OutcomeSucceeded},
			{ID: "b1", ParentID: "e1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryOutboundACL, Name: "Out", Contract: "ordering.integration.placed.v1", Mapping: "domain.Placed -> placed.v1 (Protobuf)", Outcome: choreo.OutcomeSucceeded},
			{ID: "p1", ParentID: "e1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindProjection, Name: "order_summaries", ReadModel: "ordering.order_summaries", Operation: "upsert", Delivery: choreo.DeliveryInline, Outcome: choreo.OutcomeSucceeded},
		})
		if err != nil {
			t.Fatalf("Canonicalize head: %v", err)
		}
		full, err := diff.Compare(base, head)
		if err != nil {
			t.Fatalf("Compare full: %v", err)
		}
		if full.Summary.ChangedNodes != 3 {
			t.Fatalf("default Compare should report 3 changed nodes (error, metadata, mapping), got %+v", full.Summary)
		}
		structural, err := diff.Compare(base, head, nil, diff.WithStructural())
		if err != nil {
			t.Fatalf("Compare structural: %v", err)
		}
		if structural.Summary.ChangedNodes != 0 || structural.Summary.TouchedFlows != 0 {
			t.Fatalf("WithStructural should ignore metadata/mapping/error, got %+v", structural.Summary)
		}

		// Real drift on every structural field must still be caught in structural mode.
		fieldCases := []struct {
			name   string
			mutate func([]choreo.RawNode) []choreo.RawNode
		}{
			{
				name: "outcome",
				mutate: func(n []choreo.RawNode) []choreo.RawNode {
					n[0].Outcome = choreo.OutcomeSucceeded
					return n
				},
			},
			{
				name: "readModel",
				mutate: func(n []choreo.RawNode) []choreo.RawNode {
					n[3].ReadModel = "ordering.other_table"
					return n
				},
			},
			{
				name: "operation",
				mutate: func(n []choreo.RawNode) []choreo.RawNode {
					n[3].Operation = "delete"
					return n
				},
			},
			{
				name: "delivery",
				mutate: func(n []choreo.RawNode) []choreo.RawNode {
					n[3].Delivery = choreo.DeliveryAsync
					return n
				},
			},
			{
				name: "actor",
				mutate: func(n []choreo.RawNode) []choreo.RawNode {
					n[0].Actor = "SupportAgent"
					return n
				},
			},
			{
				name: "external",
				mutate: func(n []choreo.RawNode) []choreo.RawNode {
					n[0].External = "Webhook"
					return n
				},
			},
			{
				name: "contract",
				mutate: func(n []choreo.RawNode) []choreo.RawNode {
					n[2].Contract = "ordering.integration.placed.v2"
					return n
				},
			},
			{
				name: "boundaryRole",
				mutate: func(n []choreo.RawNode) []choreo.RawNode {
					n[2].BoundaryRole = choreo.BoundaryInboundACL
					return n
				},
			},
			{
				name: "edge reparented",
				mutate: func(n []choreo.RawNode) []choreo.RawNode {
					n[3].ParentID = "c1"
					return n
				},
			},
		}
		for _, tc := range fieldCases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				nodes := []choreo.RawNode{
					{ID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindCommand, Name: "Place", Outcome: choreo.OutcomeRejected},
					{ID: "e1", ParentID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindEvent, Name: "Placed", Outcome: choreo.OutcomeSucceeded},
					{ID: "b1", ParentID: "e1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryOutboundACL, Name: "Out", Contract: "ordering.integration.placed.v1", Outcome: choreo.OutcomeSucceeded},
					{ID: "p1", ParentID: "e1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindProjection, Name: "order_summaries", ReadModel: "ordering.order_summaries", Operation: "upsert", Delivery: choreo.DeliveryInline, Outcome: choreo.OutcomeSucceeded},
				}
				nodes = tc.mutate(nodes)
				mutated, mErr := choreo.Canonicalize(nodes)
				if mErr != nil {
					t.Fatalf("Canonicalize(%s): %v", tc.name, mErr)
				}
				driftDiff, dErr := diff.Compare(base, mutated, diff.WithStructural())
				if dErr != nil {
					t.Fatalf("Compare(%s): %v", tc.name, dErr)
				}
				s := driftDiff.Summary
				if s.ChangedNodes+s.AddedNodes+s.RemovedNodes+s.AddedEdges+s.RemovedEdges == 0 {
					t.Fatalf("WithStructural failed to detect %s drift: %+v", tc.name, s)
				}
			})
		}
	})
}

func TestCompare_SiblingReturnCopyRootsWithVolatileCommandID(t *testing.T) {
	t.Parallel()

	makeSnap := func(succCmdID, noopCmdID string, reverse bool) *choreo.Snapshot {
		t.Helper()
		succeeded := make([]choreo.RawNode, 0, 3)
		succeeded = append(succeeded,
			choreo.RawNode{
				ID:       "c-succ",
				TraceID:  "t-succ",
				FlowKey:  "duplicate-return-noop",
				Actor:    "Clerk",
				BC:       "loans",
				Kind:     choreo.KindCommand,
				Name:     "ReturnCopy",
				Outcome:  choreo.OutcomeSucceeded,
				Metadata: map[string]any{"commandId": succCmdID},
			},
			choreo.RawNode{
				ID:       "e-succ",
				ParentID: "c-succ",
				TraceID:  "t-succ",
				FlowKey:  "duplicate-return-noop",
				BC:       "loans",
				Kind:     choreo.KindEvent,
				Name:     "CopyReturned",
				Outcome:  choreo.OutcomeSucceeded,
				Metadata: map[string]any{"eventId": "ev-" + succCmdID},
			},
		)
		noop := choreo.RawNode{
			ID:       "c-noop",
			TraceID:  "t-noop",
			FlowKey:  "duplicate-return-noop",
			Actor:    "Clerk",
			BC:       "loans",
			Kind:     choreo.KindCommand,
			Name:     "ReturnCopy",
			Outcome:  choreo.OutcomeSucceeded,
			Metadata: map[string]any{"commandId": noopCmdID},
		}
		var raw []choreo.RawNode
		if reverse {
			raw = append([]choreo.RawNode{noop}, succeeded...)
		} else {
			succeeded = append(succeeded, noop)
			raw = succeeded
		}
		snap, err := choreo.Canonicalize(raw)
		if err != nil {
			t.Fatalf("Canonicalize: %v", err)
		}
		return snap
	}

	base := makeSnap("zzzz-9999", "0000-1111", false)
	head := makeSnap("1111-aaaa", "ffff-bbbb", true)
	d, err := diff.Compare(base, head)
	if err != nil {
		t.Fatalf("Compare: %v", err)
	}
	if d.Summary.AddedNodes != 0 || d.Summary.RemovedNodes != 0 || d.Summary.ChangedNodes != 0 ||
		d.Summary.AddedEdges != 0 || d.Summary.RemovedEdges != 0 || d.Summary.TouchedFlows != 0 {
		t.Fatalf("expected 0 diff changes across volatile commandIds and input order, got %+v", d.Summary)
	}
}

func multiHopContractRawNodes(traceID, flowKey, contract string) []choreo.RawNode {
	prefix := flowKey + "-"
	return []choreo.RawNode{
		{ID: prefix + "c1", TraceID: traceID, FlowKey: flowKey, BC: "ordering", Kind: choreo.KindCommand, Name: "PlaceOrder", Outcome: choreo.OutcomeSucceeded},
		{ID: prefix + "e1", ParentID: prefix + "c1", TraceID: traceID, FlowKey: flowKey, BC: "ordering", Kind: choreo.KindEvent, Name: "OrderPlaced", Outcome: choreo.OutcomeSucceeded},
		{ID: prefix + "o1", ParentID: prefix + "e1", TraceID: traceID, FlowKey: flowKey, BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryOutboundACL, Name: "Out", Contract: contract, Outcome: choreo.OutcomeSucceeded},
		{ID: prefix + "i1", ParentID: prefix + "o1", TraceID: traceID, FlowKey: flowKey, BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryIntegrationEvent, Name: "OrderPlacedIntegration", Contract: contract, Outcome: choreo.OutcomeSucceeded},
		{ID: prefix + "a1", ParentID: prefix + "i1", TraceID: traceID, FlowKey: flowKey, BC: "billing", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryInboundACL, Name: "In", Contract: contract, Outcome: choreo.OutcomeSucceeded},
		{ID: prefix + "pol1", ParentID: prefix + "a1", TraceID: traceID, FlowKey: flowKey, BC: "billing", Kind: choreo.KindPolicy, Name: "PostInvoicePolicy", Outcome: choreo.OutcomeSucceeded},
		{ID: prefix + "c2", ParentID: prefix + "pol1", TraceID: traceID, FlowKey: flowKey, BC: "billing", Kind: choreo.KindCommand, Name: "PostInvoice", Outcome: choreo.OutcomeSucceeded},
		{ID: prefix + "e2", ParentID: prefix + "c2", TraceID: traceID, FlowKey: flowKey, BC: "billing", Kind: choreo.KindEvent, Name: "InvoicePosted", Outcome: choreo.OutcomeSucceeded},
		{ID: prefix + "proj1", ParentID: prefix + "e2", TraceID: traceID, FlowKey: flowKey, BC: "billing", Kind: choreo.KindProjection, Name: "InvoiceLedger", ReadModel: "billing.invoice_ledger", Operation: "insert", Outcome: choreo.OutcomeSucceeded},
		{ID: prefix + "ext1", ParentID: prefix + "proj1", TraceID: traceID, FlowKey: flowKey, BC: "", Kind: choreo.KindExternal, Name: "LedgerWebhook", External: "LedgerWebhook", Outcome: choreo.OutcomeSucceeded},
		{ID: prefix + "down1", ParentID: prefix + "ext1", TraceID: traceID, FlowKey: flowKey, BC: "billing", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryIntegrationEvent, Name: "InvoicePostedIntegration", Contract: "billing.integration.posted.v1", Outcome: choreo.OutcomeSucceeded},
	}
}

func assertEdgesAndMermaidValid(t *testing.T, d *diff.ChoreographyDiff) {
	t.Helper()
	nodeIDs := make(map[string]bool, len(d.Nodes))
	for i := range d.Nodes {
		nodeIDs[d.Nodes[i].ID] = true
	}
	for i := range d.Edges {
		e := d.Edges[i]
		if !nodeIDs[e.From] {
			t.Fatalf("edge %q -> %q references missing From node ID", e.From, e.To)
		}
		if !nodeIDs[e.To] {
			t.Fatalf("edge %q -> %q references missing To node ID", e.From, e.To)
		}
	}

	md, err := diff.RenderMarkdown(d)
	if err != nil {
		t.Fatalf("RenderMarkdown: %v", err)
	}
	if !strings.Contains(md, "flowchart LR") {
		t.Fatalf("expected Mermaid preview in markdown:\n%s", md)
	}
	start := strings.Index(md, "```mermaid\n")
	if start < 0 {
		t.Fatalf("missing mermaid fence:\n%s", md)
	}
	rest := md[start+len("```mermaid\n"):]
	end := strings.Index(rest, "\n```")
	if end < 0 {
		t.Fatalf("unclosed mermaid fence:\n%s", md)
	}
	defined := make(map[string]bool)
	for _, rawLine := range strings.Split(rest[:end], "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || line == "flowchart LR" {
			continue
		}
		if idx := strings.Index(line, `["`); idx > 0 {
			defined[line[:idx]] = true
			continue
		}
		parts := strings.Fields(line)
		if len(parts) != 3 {
			t.Fatalf("unexpected mermaid line %q", line)
		}
		if !defined[parts[0]] || !defined[parts[2]] {
			t.Fatalf("mermaid edge %q references undefined node alias (defined=%v)", line, defined)
		}
	}
}

func TestCompare_ContractVersionBumpPreservesDownstreamSubgraph(t *testing.T) {
	t.Parallel()

	const (
		v1 = "ordering.integration.placed.v1"
		v2 = "ordering.integration.placed.v2"
	)

	mustCanon := func(t *testing.T, raw []choreo.RawNode) *choreo.Snapshot {
		t.Helper()
		snap, err := choreo.Canonicalize(raw)
		if err != nil {
			t.Fatalf("Canonicalize: %v", err)
		}
		return snap
	}

	t.Run("multi-hop v1 to v2 matches downstream nodes and preserves contract gates", func(t *testing.T) {
		t.Parallel()
		base := mustCanon(t, multiHopContractRawNodes("t1", "primary", v1))
		head := mustCanon(t, multiHopContractRawNodes("t1", "primary", v2))

		d, err := diff.Compare(base, head)
		if err != nil {
			t.Fatalf("Compare: %v", err)
		}
		if d.Summary.AddedNodes != 3 || d.Summary.RemovedNodes != 3 || d.Summary.ChangedNodes != 0 || d.Summary.UnchangedNodes != 8 {
			t.Fatalf("unexpected node summary: %+v, want +3/-3/~0/8 unchanged", d.Summary)
		}
		if d.Summary.AddedEdges != 4 || d.Summary.RemovedEdges != 4 {
			t.Fatalf("unexpected edge summary: %+v, want +4/-4 edges", d.Summary)
		}
		if d.Summary.ChangedContracts != 2 || d.Summary.RemovedContracts != 1 {
			t.Fatalf("unexpected contract summary: %+v, want 2 changed / 1 removed", d.Summary)
		}
		if d.Summary.TouchedFlows != 1 {
			t.Fatalf("TouchedFlows = %d, want 1", d.Summary.TouchedFlows)
		}

		unchangedEdges := 0
		for i := range d.Edges {
			if d.Edges[i].Status == diff.StatusUnchanged {
				unchangedEdges++
			}
		}
		if unchangedEdges != 6 {
			t.Fatalf("unchanged edges = %d, want 6 (1 upstream + 5 downstream)", unchangedEdges)
		}

		var sawDownstreamContractUnchanged bool
		for i := range d.Nodes {
			n := d.Nodes[i]
			if n.Contract == v1 && n.Status != diff.StatusRemoved {
				t.Fatalf("expected v1 boundary node %q to be removed, got %s", n.ID, n.Status)
			}
			if n.Contract == v2 && n.Status != diff.StatusAdded {
				t.Fatalf("expected v2 boundary node %q to be added, got %s", n.ID, n.Status)
			}
			if n.Contract == "billing.integration.posted.v1" && n.Status == diff.StatusUnchanged {
				sawDownstreamContractUnchanged = true
			}
		}
		if !sawDownstreamContractUnchanged {
			t.Fatal("expected downstream unchanged contract billing.integration.posted.v1 to be StatusUnchanged")
		}

		if err := diff.Check(d, diff.CheckConfig{FailOnRemovedContracts: true}); err == nil {
			t.Fatal("expected FailOnRemovedContracts to fail without DeprecatedContracts")
		}
		if err := diff.Check(d, diff.CheckConfig{
			FailOnRemovedContracts: true,
			DeprecatedContracts:    map[string]bool{v1: true},
		}); err != nil {
			t.Fatalf("expected FailOnRemovedContracts to pass when v1 is deprecated, got %v", err)
		}
		if err := diff.Check(d, diff.CheckConfig{
			FailOnRemovedNodes:  true,
			DeprecatedContracts: map[string]bool{v1: true},
		}); err == nil {
			t.Fatal("expected FailOnRemovedNodes to still fail even when v1 is deprecated")
		}

		assertEdgesAndMermaidValid(t, d)
	})

	t.Run("v1 to v2 with downstream field change reports StatusChanged", func(t *testing.T) {
		t.Parallel()
		base := mustCanon(t, multiHopContractRawNodes("t1", "primary", v1))
		headRaw := multiHopContractRawNodes("t1", "primary", v2)
		headRaw[8].Operation = "upsert"
		head := mustCanon(t, headRaw)

		d, err := diff.Compare(base, head)
		if err != nil {
			t.Fatalf("Compare: %v", err)
		}
		if d.Summary.AddedNodes != 3 || d.Summary.RemovedNodes != 3 || d.Summary.ChangedNodes != 1 || d.Summary.UnchangedNodes != 7 {
			t.Fatalf("unexpected summary: %+v, want +3/-3/~1/7 unchanged", d.Summary)
		}
		var sawOperation bool
		for i := range d.Nodes {
			n := d.Nodes[i]
			if n.Name == "InvoiceLedger" && n.Status == diff.StatusChanged &&
				len(n.ChangedFields) == 1 && n.ChangedFields[0].Field == "operation" &&
				n.ChangedFields[0].Before == "insert" && n.ChangedFields[0].After == "upsert" {
				sawOperation = true
			}
		}
		if !sawOperation {
			t.Fatalf("missing expected operation FieldChange in %+v", d.Nodes)
		}
		assertEdgesAndMermaidValid(t, d)
	})

	t.Run("v1 to v2 with downstream node deletion keeps leaf removed and edges valid", func(t *testing.T) {
		t.Parallel()
		baseRaw := append(multiHopContractRawNodes("t1", "primary", v1), choreo.RawNode{
			ID: "primary-del1", ParentID: "primary-e2", TraceID: "t1", FlowKey: "primary",
			BC: "billing", Kind: choreo.KindProjection, Name: "DeprecatedAuditView",
			Outcome: choreo.OutcomeSucceeded,
		})
		base := mustCanon(t, baseRaw)
		head := mustCanon(t, multiHopContractRawNodes("t1", "primary", v2))

		d, err := diff.Compare(base, head)
		if err != nil {
			t.Fatalf("Compare: %v", err)
		}
		if d.Summary.AddedNodes != 3 || d.Summary.RemovedNodes != 4 || d.Summary.ChangedNodes != 0 || d.Summary.UnchangedNodes != 8 {
			t.Fatalf("unexpected summary: %+v, want +3/-4/~0/8 unchanged", d.Summary)
		}
		var sawDeletedLeaf, sawDeletedEdge bool
		var deletedID string
		for i := range d.Nodes {
			if d.Nodes[i].Name == "DeprecatedAuditView" && d.Nodes[i].Status == diff.StatusRemoved {
				sawDeletedLeaf = true
				deletedID = d.Nodes[i].ID
			}
		}
		for i := range d.Edges {
			if d.Edges[i].To == deletedID && d.Edges[i].Status == diff.StatusRemoved {
				sawDeletedEdge = true
			}
		}
		if !sawDeletedLeaf || !sawDeletedEdge {
			t.Fatalf("expected removed leaf (%v) and removed incident edge (%v)", sawDeletedLeaf, sawDeletedEdge)
		}
		assertEdgesAndMermaidValid(t, d)
	})

	t.Run("v1 to v2 with downstream node addition keeps leaf added", func(t *testing.T) {
		t.Parallel()
		base := mustCanon(t, multiHopContractRawNodes("t1", "primary", v1))
		headRaw := append(multiHopContractRawNodes("t1", "primary", v2), choreo.RawNode{
			ID: "primary-add1", ParentID: "primary-e2", TraceID: "t1", FlowKey: "primary",
			BC: "billing", Kind: choreo.KindProjection, Name: "RealtimeAnalytics",
			Outcome: choreo.OutcomeSucceeded,
		})
		head := mustCanon(t, headRaw)

		d, err := diff.Compare(base, head)
		if err != nil {
			t.Fatalf("Compare: %v", err)
		}
		if d.Summary.AddedNodes != 4 || d.Summary.RemovedNodes != 3 || d.Summary.ChangedNodes != 0 || d.Summary.UnchangedNodes != 8 {
			t.Fatalf("unexpected summary: %+v, want +4/-3/~0/8 unchanged", d.Summary)
		}
		assertEdgesAndMermaidValid(t, d)
	})

	t.Run("multi-flow dual publish keeps legacy unchanged and primary scoped to boundary", func(t *testing.T) {
		t.Parallel()
		baseRaw := append(
			multiHopContractRawNodes("t1", "flow-legacy", v1),
			multiHopContractRawNodes("t2", "flow-primary", v1)...,
		)
		headRaw := append(
			multiHopContractRawNodes("t1", "flow-legacy", v1),
			multiHopContractRawNodes("t2", "flow-primary", v2)...,
		)
		d, err := diff.Compare(mustCanon(t, baseRaw), mustCanon(t, headRaw))
		if err != nil {
			t.Fatalf("Compare: %v", err)
		}
		if d.Summary.RemovedContracts != 0 || d.Summary.TouchedFlows != 1 {
			t.Fatalf("unexpected summary: %+v, want RemovedContracts=0 TouchedFlows=1", d.Summary)
		}
		if err := diff.Check(d, diff.CheckConfig{FailOnRemovedContracts: true}); err != nil {
			t.Fatalf("FailOnRemovedContracts failed unexpectedly: %v", err)
		}
		var sawLegacy, sawPrimary bool
		for i := range d.Flows {
			f := d.Flows[i]
			switch f.FlowKey {
			case "flow-legacy":
				sawLegacy = true
				if f.Status != diff.StatusUnchanged || f.Added != 0 || f.Removed != 0 || f.Changed != 0 {
					t.Fatalf("expected flow-legacy unchanged, got %+v", f)
				}
			case "flow-primary":
				sawPrimary = true
				if f.Status != diff.StatusChanged || f.Added != 3 || f.Removed != 3 || f.Changed != 0 || f.Unchanged != 8 {
					t.Fatalf("expected flow-primary +3/-3/~0/8 unchanged, got %+v", f)
				}
			default:
				t.Fatalf("unexpected flow %+v", f)
			}
		}
		if !sawLegacy || !sawPrimary {
			t.Fatalf("missing flows: legacy=%v primary=%v", sawLegacy, sawPrimary)
		}
		assertEdgesAndMermaidValid(t, d)
	})

	t.Run("ambiguous duplicate unmatched downstream nodes are not mis-paired", func(t *testing.T) {
		t.Parallel()
		base := mustCanon(t, []choreo.RawNode{
			{ID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindCommand, Name: "Place", Outcome: choreo.OutcomeSucceeded},
			{ID: "o1", ParentID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryOutboundACL, Name: "Out", Contract: "ordering.integration.placed.v1", Outcome: choreo.OutcomeSucceeded},
			{ID: "p1", ParentID: "o1", TraceID: "t1", FlowKey: "f1", BC: "billing", Kind: choreo.KindPolicy, Name: "Handle", Outcome: choreo.OutcomeSucceeded},
			{ID: "o2", ParentID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryOutboundACL, Name: "Out", Contract: "ordering.integration.placed.v2", Outcome: choreo.OutcomeSucceeded},
			{ID: "p2", ParentID: "o2", TraceID: "t1", FlowKey: "f1", BC: "billing", Kind: choreo.KindPolicy, Name: "Handle", Outcome: choreo.OutcomeSucceeded},
		})
		head := mustCanon(t, []choreo.RawNode{
			{ID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindCommand, Name: "Place", Outcome: choreo.OutcomeSucceeded},
			{ID: "o3", ParentID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryOutboundACL, Name: "Out", Contract: "ordering.integration.placed.v3", Outcome: choreo.OutcomeSucceeded},
			{ID: "p3", ParentID: "o3", TraceID: "t1", FlowKey: "f1", BC: "billing", Kind: choreo.KindPolicy, Name: "Handle", Outcome: choreo.OutcomeSucceeded},
			{ID: "o4", ParentID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryOutboundACL, Name: "Out", Contract: "ordering.integration.placed.v4", Outcome: choreo.OutcomeSucceeded},
			{ID: "p4", ParentID: "o4", TraceID: "t1", FlowKey: "f1", BC: "billing", Kind: choreo.KindPolicy, Name: "Handle", Outcome: choreo.OutcomeSucceeded},
		})
		d, err := diff.Compare(base, head)
		if err != nil {
			t.Fatalf("Compare: %v", err)
		}
		if d.Summary.AddedNodes != 4 || d.Summary.RemovedNodes != 4 || d.Summary.ChangedNodes != 0 || d.Summary.UnchangedNodes != 1 {
			t.Fatalf("ambiguous lineage keys must not be paired, got %+v", d.Summary)
		}
	})

	t.Run("unrelated non-contract ancestor rename is not collapsed", func(t *testing.T) {
		t.Parallel()
		makeExtSnap := func(ext string) *choreo.Snapshot {
			return mustCanon(t, []choreo.RawNode{
				{ID: "c1", TraceID: "t1", FlowKey: "pay", BC: "payments", Kind: choreo.KindCommand, Name: "Charge", Outcome: choreo.OutcomeSucceeded},
				{ID: "a1", ParentID: "c1", TraceID: "t1", FlowKey: "pay", BC: "payments", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryOutboundACL, Name: "GatewayACL", External: ext, Outcome: choreo.OutcomeSucceeded},
				{ID: "x1", ParentID: "a1", TraceID: "t1", FlowKey: "pay", BC: "", Kind: choreo.KindExternal, Name: "Gateway", External: ext, Outcome: choreo.OutcomeSucceeded},
				{ID: "ch1", ParentID: "x1", TraceID: "t1", FlowKey: "pay", BC: "payments", Kind: choreo.KindEvent, Name: "GatewayCalled", Outcome: choreo.OutcomeSucceeded},
			})
		}
		d, err := diff.Compare(makeExtSnap("Stripe"), makeExtSnap("Adyen"))
		if err != nil {
			t.Fatalf("Compare: %v", err)
		}
		if d.Summary.AddedNodes != 3 || d.Summary.RemovedNodes != 3 || d.Summary.UnchangedNodes != 1 {
			t.Fatalf("non-contract ancestor rename must not collapse child, got %+v", d.Summary)
		}
	})

	t.Run("external gateway ending in .v1 is not treated as a contract version bump", func(t *testing.T) {
		t.Parallel()
		makeExtSnap := func(ext string) *choreo.Snapshot {
			return mustCanon(t, []choreo.RawNode{
				{ID: "c1", TraceID: "t1", FlowKey: "pay", BC: "payments", Kind: choreo.KindCommand, Name: "Charge", Outcome: choreo.OutcomeSucceeded},
				{ID: "a1", ParentID: "c1", TraceID: "t1", FlowKey: "pay", BC: "payments", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryOutboundACL, Name: "GatewayACL", External: ext, Outcome: choreo.OutcomeSucceeded},
				{ID: "x1", ParentID: "a1", TraceID: "t1", FlowKey: "pay", BC: "", Kind: choreo.KindExternal, Name: "Gateway", External: ext, Outcome: choreo.OutcomeSucceeded},
				{ID: "ch1", ParentID: "x1", TraceID: "t1", FlowKey: "pay", BC: "payments", Kind: choreo.KindEvent, Name: "GatewayCalled", Outcome: choreo.OutcomeSucceeded},
			})
		}
		d, err := diff.Compare(makeExtSnap("api.v1"), makeExtSnap("api.v2"))
		if err != nil {
			t.Fatalf("Compare: %v", err)
		}
		if d.Summary.AddedNodes != 3 || d.Summary.RemovedNodes != 3 || d.Summary.UnchangedNodes != 1 {
			t.Fatalf("ext:api.v1 -> ext:api.v2 must not collapse child, got %+v", d.Summary)
		}
		if d.Summary.ChangedContracts != 0 || d.Summary.RemovedContracts != 0 {
			t.Fatalf("expected 0 contract counts for external gateway version swap, got %+v", d.Summary)
		}

		// Also guard synthetic unescaped ext:api.v1 / ext:api.v2 ancestor segments.
		synthBase := &choreo.Snapshot{
			Nodes: []choreo.Node{
				{ID: "payments:boundary:GatewayACL:pay:ext:api.v1/payments:event:Called:pay:", TraceID: "t1", FlowKey: "pay", BC: "payments", Kind: choreo.KindEvent, Name: "Called"},
			},
			Flows: []choreo.Flow{
				{TraceID: "t1", AnchorNodeID: "payments:boundary:GatewayACL:pay:ext:api.v1/payments:event:Called:pay:", FlowKey: "pay", BC: "payments", Kind: choreo.KindEvent, Name: "Called"},
			},
		}
		synthHead := &choreo.Snapshot{
			Nodes: []choreo.Node{
				{ID: "payments:boundary:GatewayACL:pay:ext:api.v2/payments:event:Called:pay:", TraceID: "t1", FlowKey: "pay", BC: "payments", Kind: choreo.KindEvent, Name: "Called"},
			},
			Flows: []choreo.Flow{
				{TraceID: "t1", AnchorNodeID: "payments:boundary:GatewayACL:pay:ext:api.v2/payments:event:Called:pay:", FlowKey: "pay", BC: "payments", Kind: choreo.KindEvent, Name: "Called"},
			},
		}
		synthDiff, err := diff.Compare(synthBase, synthHead)
		if err != nil {
			t.Fatalf("Compare synthetic ext: %v", err)
		}
		if synthDiff.Summary.AddedNodes != 1 || synthDiff.Summary.RemovedNodes != 1 || synthDiff.Summary.UnchangedNodes != 0 {
			t.Fatalf("unescaped ext:api.v1 -> ext:api.v2 must not collapse child, got %+v", synthDiff.Summary)
		}
	})

	t.Run("WithStructural ignores metadata mapping and error drift on matched downstream nodes", func(t *testing.T) {
		t.Parallel()
		baseRaw := multiHopContractRawNodes("t1", "primary", v1)
		baseRaw[8].Outcome = choreo.OutcomeRejected
		headRaw := multiHopContractRawNodes("t1", "primary", v2)
		headRaw[7].Metadata = map[string]any{"eventVersion": 2}
		headRaw[8].Outcome = choreo.OutcomeRejected
		headRaw[8].Error = "transient retry"
		headRaw[10].Mapping = "InvoicePosted -> posted.v1 (Protobuf)"

		base := mustCanon(t, baseRaw)
		head := mustCanon(t, headRaw)

		full, err := diff.Compare(base, head)
		if err != nil {
			t.Fatalf("Compare full: %v", err)
		}
		if full.Summary.ChangedNodes != 3 {
			t.Fatalf("default Compare expected 3 changed downstream nodes, got %+v", full.Summary)
		}
		structural, err := diff.Compare(base, head, diff.WithStructural())
		if err != nil {
			t.Fatalf("Compare structural: %v", err)
		}
		if structural.Summary.AddedNodes != 3 || structural.Summary.RemovedNodes != 3 || structural.Summary.ChangedNodes != 0 || structural.Summary.UnchangedNodes != 8 {
			t.Fatalf("WithStructural expected +3/-3/~0/8 unchanged, got %+v", structural.Summary)
		}
	})

	t.Run("downstream contract mapping change counts in ChangedContracts", func(t *testing.T) {
		t.Parallel()
		baseRaw := multiHopContractRawNodes("t1", "primary", v1)
		headRaw := multiHopContractRawNodes("t1", "primary", v2)
		headRaw[10].Mapping = "InvoicePosted -> posted.v1 (v2-map)"

		d, err := diff.Compare(mustCanon(t, baseRaw), mustCanon(t, headRaw))
		if err != nil {
			t.Fatalf("Compare: %v", err)
		}
		if d.Summary.ChangedNodes != 1 || d.Summary.ChangedContracts != 3 || d.Summary.RemovedContracts != 1 {
			t.Fatalf("expected 1 changed downstream contract node and 3 changed / 1 removed contracts, got %+v", d.Summary)
		}
	})

	t.Run("ancestor disambiguation suffix is preserved when matching", func(t *testing.T) {
		t.Parallel()
		makeDupAncestor := func(contract string) *choreo.Snapshot {
			return mustCanon(t, []choreo.RawNode{
				{ID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindCommand, Name: "Place", Outcome: choreo.OutcomeSucceeded},
				{ID: "o1", ParentID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryOutboundACL, Name: "Out", Contract: contract, Outcome: choreo.OutcomeSucceeded},
				{ID: "p1", ParentID: "o1", TraceID: "t1", FlowKey: "f1", BC: "billing", Kind: choreo.KindPolicy, Name: "HandleA", Outcome: choreo.OutcomeSucceeded},
				{ID: "o2", ParentID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryOutboundACL, Name: "Out", Contract: contract, Outcome: choreo.OutcomeSucceeded},
				{ID: "p2", ParentID: "o2", TraceID: "t1", FlowKey: "f1", BC: "billing", Kind: choreo.KindPolicy, Name: "HandleB", Outcome: choreo.OutcomeSucceeded},
			})
		}
		d, err := diff.Compare(makeDupAncestor(v1), makeDupAncestor(v2))
		if err != nil {
			t.Fatalf("Compare: %v", err)
		}
		if d.Summary.AddedNodes != 2 || d.Summary.RemovedNodes != 2 || d.Summary.UnchangedNodes != 3 {
			t.Fatalf("expected both #2-disambiguated downstream policies to match, got %+v", d.Summary)
		}

		// Mismatched # suffix must not pair.
		mismatchBase := &choreo.Snapshot{
			Nodes: []choreo.Node{
				{ID: "ordering:boundary:Out:f1:" + v1 + "/billing:policy:Handle:f1:", TraceID: "t1", FlowKey: "f1", BC: "billing", Kind: choreo.KindPolicy, Name: "Handle"},
			},
			Flows: []choreo.Flow{
				{TraceID: "t1", AnchorNodeID: "ordering:boundary:Out:f1:" + v1 + "/billing:policy:Handle:f1:", FlowKey: "f1", BC: "billing", Kind: choreo.KindPolicy, Name: "Handle"},
			},
		}
		mismatchHead := &choreo.Snapshot{
			Nodes: []choreo.Node{
				{ID: "ordering:boundary:Out:f1:" + v2 + "#2/billing:policy:Handle:f1:", TraceID: "t1", FlowKey: "f1", BC: "billing", Kind: choreo.KindPolicy, Name: "Handle"},
			},
			Flows: []choreo.Flow{
				{TraceID: "t1", AnchorNodeID: "ordering:boundary:Out:f1:" + v2 + "#2/billing:policy:Handle:f1:", FlowKey: "f1", BC: "billing", Kind: choreo.KindPolicy, Name: "Handle"},
			},
		}
		mismatchDiff, err := diff.Compare(mismatchBase, mismatchHead)
		if err != nil {
			t.Fatalf("Compare mismatch suffix: %v", err)
		}
		if mismatchDiff.Summary.AddedNodes != 1 || mismatchDiff.Summary.RemovedNodes != 1 || mismatchDiff.Summary.UnchangedNodes != 0 {
			t.Fatalf("mismatched # suffix must not pair, got %+v", mismatchDiff.Summary)
		}
	})
}

func treasuryBoundaryRawNodes(traceID, flowKey, ieName, contract string) []choreo.RawNode {
	prefix := flowKey + "-"
	return []choreo.RawNode{
		{ID: prefix + "c1", TraceID: traceID, FlowKey: flowKey, BC: "expenses", Kind: choreo.KindCommand, Name: "ApproveExpense", Outcome: choreo.OutcomeSucceeded},
		{ID: prefix + "e1", ParentID: prefix + "c1", TraceID: traceID, FlowKey: flowKey, BC: "expenses", Kind: choreo.KindEvent, Name: "ExpenseApproved", Outcome: choreo.OutcomeSucceeded},
		{ID: prefix + "o1", ParentID: prefix + "e1", TraceID: traceID, FlowKey: flowKey, BC: "expenses", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryOutboundACL, Name: "ExpenseApproved Outbound ACL", Contract: contract, Outcome: choreo.OutcomeSucceeded},
		{ID: prefix + "i1", ParentID: prefix + "o1", TraceID: traceID, FlowKey: flowKey, BC: "expenses", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryIntegrationEvent, Name: ieName, Contract: contract, Outcome: choreo.OutcomeSucceeded},
		{ID: prefix + "a1", ParentID: prefix + "i1", TraceID: traceID, FlowKey: flowKey, BC: "treasury", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryInboundACL, Name: "Expense Approved Inbound ACL", Contract: contract, Outcome: choreo.OutcomeSucceeded},
		{ID: prefix + "pol1", ParentID: prefix + "a1", TraceID: traceID, FlowKey: flowKey, BC: "treasury", Kind: choreo.KindPolicy, Name: "ExpenseApprovedPolicy", Outcome: choreo.OutcomeSucceeded},
		{ID: prefix + "c2", ParentID: prefix + "pol1", TraceID: traceID, FlowKey: flowKey, BC: "treasury", Kind: choreo.KindCommand, Name: "QueuePayout", Outcome: choreo.OutcomeSucceeded},
		{ID: prefix + "e2", ParentID: prefix + "c2", TraceID: traceID, FlowKey: flowKey, BC: "treasury", Kind: choreo.KindEvent, Name: "PayoutQueued", Outcome: choreo.OutcomeSucceeded},
		{ID: prefix + "pol2", ParentID: prefix + "e2", TraceID: traceID, FlowKey: flowKey, BC: "treasury", Kind: choreo.KindPolicy, Name: "BankPayoutPolicy", Outcome: choreo.OutcomeSucceeded},
		{ID: prefix + "acl2", ParentID: prefix + "pol2", TraceID: traceID, FlowKey: flowKey, BC: "treasury", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryOutboundACL, Name: "Bank Payout ACL", External: "BankAPI", Outcome: choreo.OutcomeSucceeded},
		{ID: prefix + "gw1", ParentID: prefix + "acl2", TraceID: traceID, FlowKey: flowKey, BC: "", Kind: choreo.KindExternal, Name: "BankPayoutGateway", External: "BankAPI", Outcome: choreo.OutcomeSucceeded},
		{ID: prefix + "proj1", ParentID: prefix + "gw1", TraceID: traceID, FlowKey: flowKey, BC: "treasury", Kind: choreo.KindProjection, Name: "payout_ledger", ReadModel: "treasury.payout_ledger", Operation: "insert", Outcome: choreo.OutcomeSucceeded},
	}
}

func TestCompare_VersionedBoundaryNameLineageAndEdges(t *testing.T) {
	t.Parallel()

	mustCanon := func(t *testing.T, raw []choreo.RawNode) *choreo.Snapshot {
		t.Helper()
		snap, err := choreo.Canonicalize(raw)
		if err != nil {
			t.Fatalf("Canonicalize: %v", err)
		}
		return snap
	}

	const (
		v1 = "expense.approved.v1"
		v2 = "expense.approved.v2"
	)

	t.Run("treasury-ledger v1 to v2 matches unchanged downstream nodes across versioned Name", func(t *testing.T) {
		t.Parallel()
		base := mustCanon(t, treasuryBoundaryRawNodes("t1", "approve", "Expense Approved v1", v1))
		head := mustCanon(t, treasuryBoundaryRawNodes("t1", "approve", "Expense Approved v2", v2))

		d, err := diff.Compare(base, head)
		if err != nil {
			t.Fatalf("Compare: %v", err)
		}
		if d.Summary.AddedNodes != 3 || d.Summary.RemovedNodes != 3 || d.Summary.ChangedNodes != 0 || d.Summary.UnchangedNodes != 9 {
			t.Fatalf("unexpected summary: %+v, want +3/-3/~0/9 unchanged", d.Summary)
		}
		if d.Summary.AddedEdges != 4 || d.Summary.RemovedEdges != 4 {
			t.Fatalf("unexpected edge summary: %+v, want +4/-4", d.Summary)
		}
		if d.Summary.ChangedContracts != 2 || d.Summary.RemovedContracts != 1 {
			t.Fatalf("unexpected contract summary: %+v, want 2 changed / 1 removed", d.Summary)
		}
		for i := range d.Nodes {
			n := d.Nodes[i]
			switch n.Contract {
			case v1:
				if n.Status != diff.StatusRemoved {
					t.Fatalf("expected v1 boundary %q removed, got %s", n.ID, n.Status)
				}
			case v2:
				if n.Status != diff.StatusAdded {
					t.Fatalf("expected v2 boundary %q added, got %s", n.ID, n.Status)
				}
			default:
				if n.Status != diff.StatusUnchanged {
					t.Fatalf("expected unchanged downstream/upstream node %q, got %s", n.ID, n.Status)
				}
			}
		}
		if err := diff.Check(d, diff.CheckConfig{FailOnRemovedContracts: true}); err == nil {
			t.Fatal("expected FailOnRemovedContracts to still catch removed v1 contract")
		}
		assertEdgesAndMermaidValid(t, d)
	})

	t.Run("supported trailing version token forms match", func(t *testing.T) {
		t.Parallel()
		cases := []struct {
			name     string
			baseName string
			headName string
		}{
			{name: "bare v1 to v2", baseName: "v1", headName: "v2"},
			{name: "Verify v1 to v2", baseName: "Verify v1", headName: "Verify v2"},
			{name: "Drive v9 to v10", baseName: "Drive v9", headName: "Drive v10"},
			{name: "dot-separated v1 to v2", baseName: "ExpenseApproved.v1", headName: "ExpenseApproved.v2"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				base := mustCanon(t, treasuryBoundaryRawNodes("t1", "f1", tc.baseName, v1))
				head := mustCanon(t, treasuryBoundaryRawNodes("t1", "f1", tc.headName, v2))
				d, err := diff.Compare(base, head)
				if err != nil {
					t.Fatalf("Compare(%s): %v", tc.name, err)
				}
				if d.Summary.AddedNodes != 3 || d.Summary.RemovedNodes != 3 || d.Summary.UnchangedNodes != 9 {
					t.Fatalf("%s: got %+v, want +3/-3/9 unchanged", tc.name, d.Summary)
				}
			})
		}
	})

	t.Run("synthetic unescaped space version token matches", func(t *testing.T) {
		t.Parallel()
		synthBase := &choreo.Snapshot{
			Nodes: []choreo.Node{
				{ID: "expenses:boundary:Expense Approved v1:f1:" + v1, TraceID: "t1", FlowKey: "f1", BC: "expenses", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryIntegrationEvent, Name: "Expense Approved v1", Contract: v1},
				{ID: "expenses:boundary:Expense Approved v1:f1:" + v1 + "/treasury:policy:Handle:f1:", TraceID: "t1", FlowKey: "f1", BC: "treasury", Kind: choreo.KindPolicy, Name: "Handle"},
			},
			Flows: []choreo.Flow{
				{TraceID: "t1", AnchorNodeID: "expenses:boundary:Expense Approved v1:f1:" + v1, FlowKey: "f1", BC: "expenses", Kind: choreo.KindBoundary, Name: "Expense Approved v1"},
			},
		}
		synthHead := &choreo.Snapshot{
			Nodes: []choreo.Node{
				{ID: "expenses:boundary:Expense Approved v2:f1:" + v2, TraceID: "t1", FlowKey: "f1", BC: "expenses", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryIntegrationEvent, Name: "Expense Approved v2", Contract: v2},
				{ID: "expenses:boundary:Expense Approved v2:f1:" + v2 + "/treasury:policy:Handle:f1:", TraceID: "t1", FlowKey: "f1", BC: "treasury", Kind: choreo.KindPolicy, Name: "Handle"},
			},
			Flows: []choreo.Flow{
				{TraceID: "t1", AnchorNodeID: "expenses:boundary:Expense Approved v2:f1:" + v2, FlowKey: "f1", BC: "expenses", Kind: choreo.KindBoundary, Name: "Expense Approved v2"},
			},
		}
		d, err := diff.Compare(synthBase, synthHead)
		if err != nil {
			t.Fatalf("Compare: %v", err)
		}
		if d.Summary.UnchangedNodes != 1 || d.Summary.AddedNodes != 1 || d.Summary.RemovedNodes != 1 {
			t.Fatalf("expected unescaped space version name to match with ancestor boundary, got %+v", d.Summary)
		}
	})

	t.Run("missing ancestor node does not normalize boundary name", func(t *testing.T) {
		t.Parallel()
		synthBase := &choreo.Snapshot{
			Nodes: []choreo.Node{
				{ID: "expenses:boundary:Expense Approved v1:f1:" + v1 + "/treasury:policy:Handle:f1:", TraceID: "t1", FlowKey: "f1", BC: "treasury", Kind: choreo.KindPolicy, Name: "Handle"},
			},
			Flows: []choreo.Flow{
				{TraceID: "t1", AnchorNodeID: "expenses:boundary:Expense Approved v1:f1:" + v1 + "/treasury:policy:Handle:f1:", FlowKey: "f1", BC: "treasury", Kind: choreo.KindPolicy, Name: "Handle"},
			},
		}
		synthHead := &choreo.Snapshot{
			Nodes: []choreo.Node{
				{ID: "expenses:boundary:Expense Approved v2:f1:" + v2 + "/treasury:policy:Handle:f1:", TraceID: "t1", FlowKey: "f1", BC: "treasury", Kind: choreo.KindPolicy, Name: "Handle"},
			},
			Flows: []choreo.Flow{
				{TraceID: "t1", AnchorNodeID: "expenses:boundary:Expense Approved v2:f1:" + v2 + "/treasury:policy:Handle:f1:", FlowKey: "f1", BC: "treasury", Kind: choreo.KindPolicy, Name: "Handle"},
			},
		}
		d, err := diff.Compare(synthBase, synthHead)
		if err != nil {
			t.Fatalf("Compare: %v", err)
		}
		if d.Summary.UnchangedNodes != 0 || d.Summary.AddedNodes != 1 || d.Summary.RemovedNodes != 1 {
			t.Fatalf("expected missing ancestor node to prevent name version normalization, got %+v", d.Summary)
		}
	})

	t.Run("genuine renames and non-version tokens stay distinct", func(t *testing.T) {
		t.Parallel()
		cases := []struct {
			name     string
			baseName string
			headName string
		}{
			{name: "Expense to Payment rename", baseName: "Expense Approved v1", headName: "Payment Approved v2"},
			{name: "Expense to Invoice rename", baseName: "Expense Approved v1", headName: "Invoice Approved v2"},
			{name: "versioned to unversioned", baseName: "Expense Approved v1", headName: "Expense Approved"},
			{name: "word ending with v before digits (rev1 vs rev2)", baseName: "Order rev1", headName: "Order rev2"},
			{name: "word containing v (Reviewed vs Archive)", baseName: "Order Reviewed", headName: "Order Archive"},
			{name: "word containing v (Service vs vortex)", baseName: "Service", headName: "vortex"},
			{name: "trailing non-digit suffix (v1 beta vs v2 beta)", baseName: "Expense Approved v1 beta", headName: "Expense Approved v2 beta"},
			{name: "bare v vs v2", baseName: "Expense Approved v", headName: "Expense Approved v2"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				base := mustCanon(t, treasuryBoundaryRawNodes("t1", "f1", tc.baseName, v1))
				head := mustCanon(t, treasuryBoundaryRawNodes("t1", "f1", tc.headName, v2))
				d, err := diff.Compare(base, head)
				if err != nil {
					t.Fatalf("Compare(%s): %v", tc.name, err)
				}
				// Upstream 2 nodes (cmd + evt) remain unchanged; boundary + all 7 downstream churn.
				if d.Summary.AddedNodes != 10 || d.Summary.RemovedNodes != 10 || d.Summary.UnchangedNodes != 2 {
					t.Fatalf("%s: expected +10/-10/2 unchanged (no collapse), got %+v", tc.name, d.Summary)
				}
			})
		}
	})

	t.Run("non-versioned names containing v match cleanly without mangling", func(t *testing.T) {
		t.Parallel()
		for _, stableName := range []string{"Order Reviewed", "Archive", "Service", "vortex"} {
			t.Run(stableName, func(t *testing.T) {
				t.Parallel()
				base := mustCanon(t, treasuryBoundaryRawNodes("t1", "f1", stableName, v1))
				head := mustCanon(t, treasuryBoundaryRawNodes("t1", "f1", stableName, v2))
				d, err := diff.Compare(base, head)
				if err != nil {
					t.Fatalf("Compare(%s): %v", stableName, err)
				}
				if d.Summary.AddedNodes != 3 || d.Summary.RemovedNodes != 3 || d.Summary.UnchangedNodes != 9 {
					t.Fatalf("%s: expected +3/-3/9 unchanged, got %+v", stableName, d.Summary)
				}
			})
		}
	})

	t.Run("non-contract and non-IntegrationEvent segments are not collapsed", func(t *testing.T) {
		t.Parallel()
		// Non-boundary (command) ancestor with versioned contract and versioned name.
		cmdBase := mustCanon(t, []choreo.RawNode{
			{ID: "c1", TraceID: "t1", FlowKey: "f1", BC: "expenses", Kind: choreo.KindCommand, Name: "Approve v1", Contract: v1, Outcome: choreo.OutcomeSucceeded},
			{ID: "e1", ParentID: "c1", TraceID: "t1", FlowKey: "f1", BC: "expenses", Kind: choreo.KindEvent, Name: "Approved", Outcome: choreo.OutcomeSucceeded},
		})
		cmdHead := mustCanon(t, []choreo.RawNode{
			{ID: "c1", TraceID: "t1", FlowKey: "f1", BC: "expenses", Kind: choreo.KindCommand, Name: "Approve v2", Contract: v2, Outcome: choreo.OutcomeSucceeded},
			{ID: "e1", ParentID: "c1", TraceID: "t1", FlowKey: "f1", BC: "expenses", Kind: choreo.KindEvent, Name: "Approved", Outcome: choreo.OutcomeSucceeded},
		})
		cmdDiff, err := diff.Compare(cmdBase, cmdHead)
		if err != nil {
			t.Fatalf("Compare command: %v", err)
		}
		if cmdDiff.Summary.AddedNodes != 2 || cmdDiff.Summary.RemovedNodes != 2 || cmdDiff.Summary.UnchangedNodes != 0 {
			t.Fatalf("command segment must not normalize fields[2], got %+v", cmdDiff.Summary)
		}

		// BoundaryOutboundACL (not BoundaryIntegrationEvent) with versioned name.
		aclBase := mustCanon(t, []choreo.RawNode{
			{ID: "c1", TraceID: "t1", FlowKey: "f1", BC: "expenses", Kind: choreo.KindCommand, Name: "Approve", Outcome: choreo.OutcomeSucceeded},
			{ID: "o1", ParentID: "c1", TraceID: "t1", FlowKey: "f1", BC: "expenses", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryOutboundACL, Name: "Out v1", Contract: v1, Outcome: choreo.OutcomeSucceeded},
			{ID: "p1", ParentID: "o1", TraceID: "t1", FlowKey: "f1", BC: "treasury", Kind: choreo.KindPolicy, Name: "Handle", Outcome: choreo.OutcomeSucceeded},
		})
		aclHead := mustCanon(t, []choreo.RawNode{
			{ID: "c1", TraceID: "t1", FlowKey: "f1", BC: "expenses", Kind: choreo.KindCommand, Name: "Approve", Outcome: choreo.OutcomeSucceeded},
			{ID: "o1", ParentID: "c1", TraceID: "t1", FlowKey: "f1", BC: "expenses", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryOutboundACL, Name: "Out v2", Contract: v2, Outcome: choreo.OutcomeSucceeded},
			{ID: "p1", ParentID: "o1", TraceID: "t1", FlowKey: "f1", BC: "treasury", Kind: choreo.KindPolicy, Name: "Handle", Outcome: choreo.OutcomeSucceeded},
		})
		aclDiff, err := diff.Compare(aclBase, aclHead)
		if err != nil {
			t.Fatalf("Compare outbound ACL: %v", err)
		}
		if aclDiff.Summary.AddedNodes != 2 || aclDiff.Summary.RemovedNodes != 2 || aclDiff.Summary.UnchangedNodes != 1 {
			t.Fatalf("non-IntegrationEvent boundary must not normalize fields[2], got %+v", aclDiff.Summary)
		}

		// External target (no contract) ending in .v1 with versioned name.
		extBase := mustCanon(t, []choreo.RawNode{
			{ID: "c1", TraceID: "t1", FlowKey: "f1", BC: "expenses", Kind: choreo.KindCommand, Name: "Charge", Outcome: choreo.OutcomeSucceeded},
			{ID: "b1", ParentID: "c1", TraceID: "t1", FlowKey: "f1", BC: "expenses", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryIntegrationEvent, Name: "Gateway v1", External: "api.v1", Outcome: choreo.OutcomeSucceeded},
			{ID: "e1", ParentID: "b1", TraceID: "t1", FlowKey: "f1", BC: "expenses", Kind: choreo.KindEvent, Name: "Called", Outcome: choreo.OutcomeSucceeded},
		})
		extHead := mustCanon(t, []choreo.RawNode{
			{ID: "c1", TraceID: "t1", FlowKey: "f1", BC: "expenses", Kind: choreo.KindCommand, Name: "Charge", Outcome: choreo.OutcomeSucceeded},
			{ID: "b1", ParentID: "c1", TraceID: "t1", FlowKey: "f1", BC: "expenses", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryIntegrationEvent, Name: "Gateway v2", External: "api.v2", Outcome: choreo.OutcomeSucceeded},
			{ID: "e1", ParentID: "b1", TraceID: "t1", FlowKey: "f1", BC: "expenses", Kind: choreo.KindEvent, Name: "Called", Outcome: choreo.OutcomeSucceeded},
		})
		extDiff, err := diff.Compare(extBase, extHead)
		if err != nil {
			t.Fatalf("Compare external: %v", err)
		}
		if extDiff.Summary.AddedNodes != 2 || extDiff.Summary.RemovedNodes != 2 || extDiff.Summary.UnchangedNodes != 1 {
			t.Fatalf("external target segment must not normalize fields[2], got %+v", extDiff.Summary)
		}

		// Non-versioned contract with versioned IntegrationEvent name.
		nvBase := mustCanon(t, []choreo.RawNode{
			{ID: "c1", TraceID: "t1", FlowKey: "f1", BC: "expenses", Kind: choreo.KindCommand, Name: "Approve", Outcome: choreo.OutcomeSucceeded},
			{ID: "b1", ParentID: "c1", TraceID: "t1", FlowKey: "f1", BC: "expenses", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryIntegrationEvent, Name: "Expense Approved v1", Contract: "expense.approved", Outcome: choreo.OutcomeSucceeded},
			{ID: "e1", ParentID: "b1", TraceID: "t1", FlowKey: "f1", BC: "treasury", Kind: choreo.KindPolicy, Name: "Handle", Outcome: choreo.OutcomeSucceeded},
		})
		nvHead := mustCanon(t, []choreo.RawNode{
			{ID: "c1", TraceID: "t1", FlowKey: "f1", BC: "expenses", Kind: choreo.KindCommand, Name: "Approve", Outcome: choreo.OutcomeSucceeded},
			{ID: "b1", ParentID: "c1", TraceID: "t1", FlowKey: "f1", BC: "expenses", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryIntegrationEvent, Name: "Expense Approved v2", Contract: "expense.approved", Outcome: choreo.OutcomeSucceeded},
			{ID: "e1", ParentID: "b1", TraceID: "t1", FlowKey: "f1", BC: "treasury", Kind: choreo.KindPolicy, Name: "Handle", Outcome: choreo.OutcomeSucceeded},
		})
		nvDiff, err := diff.Compare(nvBase, nvHead)
		if err != nil {
			t.Fatalf("Compare non-versioned contract: %v", err)
		}
		if nvDiff.Summary.AddedNodes != 2 || nvDiff.Summary.RemovedNodes != 2 || nvDiff.Summary.UnchangedNodes != 1 {
			t.Fatalf("non-versioned contract segment must not normalize fields[2], got %+v", nvDiff.Summary)
		}
	})
}

func TestRenderMarkdown_DeduplicatesContractChangeBullets(t *testing.T) {
	t.Parallel()

	extractBullets := func(t *testing.T, md string) []string {
		t.Helper()
		const header = "### Contract & Node Changes\n\n"
		idx := strings.Index(md, header)
		if idx < 0 {
			t.Fatalf("missing Contract & Node Changes section in:\n%s", md)
		}
		rest := md[idx+len(header):]
		end := strings.Index(rest, "\n\n")
		if end >= 0 {
			rest = rest[:end]
		}
		return strings.Split(strings.TrimSpace(rest), "\n")
	}

	t.Run("4 flows evolving same boundary collapse to 6 deduplicated bullets with flow count", func(t *testing.T) {
		t.Parallel()
		flows := []string{"flow-a", "flow-b", "flow-c", "flow-d"}
		baseRaw := make([]choreo.RawNode, 0, len(flows)*12)
		headRaw := make([]choreo.RawNode, 0, len(flows)*12)
		for i, fk := range flows {
			tid := "t" + string(rune('1'+i))
			baseRaw = append(baseRaw, treasuryBoundaryRawNodes(tid, fk, "Expense Approved v1", "expense.approved.v1")...)
			headRaw = append(headRaw, treasuryBoundaryRawNodes(tid, fk, "Expense Approved v2", "expense.approved.v2")...)
		}
		base, err := choreo.Canonicalize(baseRaw)
		if err != nil {
			t.Fatalf("Canonicalize base: %v", err)
		}
		head, err := choreo.Canonicalize(headRaw)
		if err != nil {
			t.Fatalf("Canonicalize head: %v", err)
		}
		d, err := diff.Compare(base, head)
		if err != nil {
			t.Fatalf("Compare: %v", err)
		}
		if d.Summary.AddedNodes != 12 || d.Summary.RemovedNodes != 12 || d.Summary.UnchangedNodes != 36 {
			t.Fatalf("unexpected 4-flow summary: %+v, want +12/-12/36 unchanged", d.Summary)
		}
		md, mdErr := diff.RenderMarkdown(d)
		if mdErr != nil {
			t.Fatalf("RenderMarkdown: %v", mdErr)
		}
		bullets := extractBullets(t, md)
		if len(bullets) != 6 {
			t.Fatalf("got %d bullets, want 6 deduplicated:\n%s", len(bullets), strings.Join(bullets, "\n"))
		}
		for _, b := range bullets {
			if !strings.HasSuffix(b, " (4 flows)") {
				t.Fatalf("expected bullet to end with ' (4 flows)': %q", b)
			}
		}
	})

	t.Run("distinct status, bc, target, and fieldDiffs are not deduplicated", func(t *testing.T) {
		t.Parallel()
		d := &diff.ChoreographyDiff{
			Nodes: []diff.DiffNode{
				{
					Node:   choreo.Node{ID: "1", FlowKey: "f1", BC: "expenses", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryIntegrationEvent, Name: "Approved", Contract: "expense.approved.v1"},
					Status: diff.StatusRemoved,
				},
				{
					Node:   choreo.Node{ID: "2", FlowKey: "f1", BC: "expenses", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryIntegrationEvent, Name: "Approved", Contract: "expense.approved.v1"},
					Status: diff.StatusAdded,
				},
				{
					Node:   choreo.Node{ID: "3", FlowKey: "f1", BC: "billing", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryIntegrationEvent, Name: "Approved", Contract: "expense.approved.v1"},
					Status: diff.StatusAdded,
				},
				{
					Node:   choreo.Node{ID: "4", FlowKey: "f1", BC: "expenses", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryIntegrationEvent, Name: "Approved", Contract: "expense.approved.v2"},
					Status: diff.StatusAdded,
				},
				{
					Node:          choreo.Node{ID: "5", FlowKey: "f1", BC: "expenses", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryIntegrationEvent, Name: "Approved", Contract: "expense.approved.v2"},
					Status:        diff.StatusChanged,
					ChangedFields: []diff.FieldChange{{Field: "mapping", Before: "a", After: "b"}},
				},
				{
					Node:          choreo.Node{ID: "6", FlowKey: "f1", BC: "expenses", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryIntegrationEvent, Name: "Approved", Contract: "expense.approved.v2"},
					Status:        diff.StatusChanged,
					ChangedFields: []diff.FieldChange{{Field: "mapping", Before: "a", After: "c"}},
				},
				{
					Node:   choreo.Node{ID: "7", FlowKey: "f1", BC: "expenses", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryIntegrationEvent, Name: "Approved", Contract: "expense.approved.v1"},
					Status: diff.StatusRemoved,
				},
			},
		}
		md, mdErr := diff.RenderMarkdown(d)
		if mdErr != nil {
			t.Fatalf("RenderMarkdown: %v", mdErr)
		}
		bullets := extractBullets(t, md)
		if len(bullets) != 6 {
			t.Fatalf("got %d bullets, want 6:\n%s", len(bullets), strings.Join(bullets, "\n"))
		}
		if !strings.HasSuffix(bullets[0], " (2 occurrences)") {
			t.Fatalf("expected same-flow duplicate to annotate '(2 occurrences)', got %q", bullets[0])
		}
		for i := 1; i < len(bullets); i++ {
			if strings.Contains(bullets[i], "flows)") || strings.Contains(bullets[i], "occurrences)") {
				t.Fatalf("expected unique bullet %d without count suffix, got %q", i, bullets[i])
			}
		}
		// Verify deterministic first-seen ordering is preserved.
		if !strings.HasPrefix(bullets[0], "- **Removed** `expenses`") ||
			!strings.HasPrefix(bullets[1], "- **Added** `expenses`") ||
			!strings.HasPrefix(bullets[2], "- **Added** `billing`") ||
			!strings.HasPrefix(bullets[3], "- **Added** `expenses`") ||
			!strings.Contains(bullets[4], "`b`") ||
			!strings.Contains(bullets[5], "`c`") {
			t.Fatalf("unexpected bullet order:\n%s", strings.Join(bullets, "\n"))
		}
	})
}

func TestCompare_DeduplicatesDuplicateNodeIDs(t *testing.T) {
	t.Parallel()

	dupEvent := choreo.Node{
		ID:      "dup",
		TraceID: "t1",
		FlowKey: "f1",
		BC:      "ordering",
		Kind:    choreo.KindEvent,
		Name:    "OrderPlaced",
	}
	dupBoundary := choreo.Node{
		ID:           "dup-boundary",
		TraceID:      "t1",
		FlowKey:      "f1",
		BC:           "ordering",
		Kind:         choreo.KindBoundary,
		BoundaryRole: choreo.BoundaryIntegrationEvent,
		Contract:     "ordering.integration.placed.v1",
		Name:         "Placed",
	}

	dupFlow := choreo.Flow{
		TraceID:      "t1",
		AnchorNodeID: "dup",
		FlowKey:      "f1",
		BC:           "ordering",
		Kind:         choreo.KindEvent,
		Name:         "OrderPlaced",
	}

	t.Run("duplicate IDs in head are counted once", func(t *testing.T) {
		t.Parallel()
		head := &choreo.Snapshot{Nodes: []choreo.Node{dupEvent, dupEvent}, Flows: []choreo.Flow{dupFlow}}
		d, err := diff.Compare(nil, head)
		if err != nil {
			t.Fatalf("Compare: %v", err)
		}
		if len(d.Nodes) != 1 || d.Summary.AddedNodes != 1 {
			t.Fatalf("got len(Nodes)=%d AddedNodes=%d, want 1 and 1", len(d.Nodes), d.Summary.AddedNodes)
		}
	})

	t.Run("duplicate IDs in base are counted once", func(t *testing.T) {
		t.Parallel()
		base := &choreo.Snapshot{
			Nodes: []choreo.Node{dupBoundary, dupBoundary},
			Flows: []choreo.Flow{{TraceID: "t1", AnchorNodeID: "dup-boundary", FlowKey: "f1", BC: "ordering", Kind: choreo.KindBoundary, Name: "Placed"}},
		}
		head := &choreo.Snapshot{}
		d, err := diff.Compare(base, head)
		if err != nil {
			t.Fatalf("Compare: %v", err)
		}
		if len(d.Nodes) != 1 || d.Summary.RemovedNodes != 1 ||
			d.Summary.ChangedContracts != 1 || d.Summary.RemovedContracts != 1 {
			t.Fatalf("got len(Nodes)=%d summary=%+v, want 1 node, 1 removed, 1 changed/removed contract",
				len(d.Nodes), d.Summary)
		}
	})

	t.Run("duplicate IDs in both base and head are matched once", func(t *testing.T) {
		t.Parallel()
		snap := &choreo.Snapshot{Nodes: []choreo.Node{dupEvent, dupEvent}, Flows: []choreo.Flow{dupFlow}}
		d, err := diff.Compare(snap, snap)
		if err != nil {
			t.Fatalf("Compare: %v", err)
		}
		if len(d.Nodes) != 1 || d.Summary.UnchangedNodes != 1 ||
			d.Summary.AddedNodes != 0 || d.Summary.RemovedNodes != 0 {
			t.Fatalf("got len(Nodes)=%d summary=%+v, want 1 unchanged node", len(d.Nodes), d.Summary)
		}
	})
}

func TestCompare_ContractRoleCounterSymmetry(t *testing.T) {
	t.Parallel()

	const contract = "ordering.integration.placed.v1"

	base := &choreo.Snapshot{
		Nodes: []choreo.Node{
			{
				ID:           "i1",
				TraceID:      "t1",
				FlowKey:      "f1",
				BC:           "ordering",
				Kind:         choreo.KindBoundary,
				BoundaryRole: choreo.BoundaryIntegrationEvent,
				Contract:     contract,
				Name:         "Placed",
			},
		},
		Flows: []choreo.Flow{
			{TraceID: "t1", AnchorNodeID: "i1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindBoundary, Name: "Placed"},
		},
	}
	headWithOutbound := &choreo.Snapshot{
		Nodes: []choreo.Node{
			base.Nodes[0],
			{
				ID:           "o1",
				TraceID:      "t1",
				FlowKey:      "f1",
				BC:           "ordering",
				Kind:         choreo.KindBoundary,
				BoundaryRole: choreo.BoundaryOutboundACL,
				Contract:     contract,
				Name:         "Placed Outbound",
			},
		},
		Flows: base.Flows,
	}

	t.Run("adding a boundary role for an existing contract increments ChangedContracts", func(t *testing.T) {
		t.Parallel()
		d, err := diff.Compare(base, headWithOutbound)
		if err != nil {
			t.Fatalf("Compare forward: %v", err)
		}
		if d.Summary.AddedNodes != 1 || d.Summary.RemovedNodes != 0 ||
			d.Summary.ChangedContracts != 1 || d.Summary.RemovedContracts != 0 {
			t.Fatalf("forward summary = %+v, want +1/-0, ChangedContracts=1, RemovedContracts=0", d.Summary)
		}
	})

	t.Run("removing that boundary role increments ChangedContracts and RemovedContracts", func(t *testing.T) {
		t.Parallel()
		d, err := diff.Compare(headWithOutbound, base)
		if err != nil {
			t.Fatalf("Compare reverse: %v", err)
		}
		if d.Summary.AddedNodes != 0 || d.Summary.RemovedNodes != 1 ||
			d.Summary.ChangedContracts != 1 || d.Summary.RemovedContracts != 1 {
			t.Fatalf("reverse summary = %+v, want +0/-1, ChangedContracts=1, RemovedContracts=1", d.Summary)
		}
	})

	t.Run("adding multiple new roles for an existing contract deduplicates ChangedContracts", func(t *testing.T) {
		t.Parallel()
		headWithTwoRoles := &choreo.Snapshot{
			Nodes: append(
				append([]choreo.Node(nil), headWithOutbound.Nodes...),
				choreo.Node{
					ID:           "a1",
					TraceID:      "t1",
					FlowKey:      "f1",
					BC:           "billing",
					Kind:         choreo.KindBoundary,
					BoundaryRole: choreo.BoundaryInboundACL,
					Contract:     contract,
					Name:         "Placed Inbound",
				},
			),
			Flows: base.Flows,
		}
		d, err := diff.Compare(base, headWithTwoRoles)
		if err != nil {
			t.Fatalf("Compare multiple roles: %v", err)
		}
		if d.Summary.AddedNodes != 2 || d.Summary.ChangedContracts != 1 || d.Summary.RemovedContracts != 0 {
			t.Fatalf("multi-role summary = %+v, want +2, ChangedContracts=1, RemovedContracts=0", d.Summary)
		}
	})
}

func TestRenderMarkdown_EscapesRefsCellsBulletsAndMermaid(t *testing.T) {
	t.Parallel()

	d := &diff.ChoreographyDiff{
		BaseRef: "main`bad\r\n```md\n# h1",
		HeadRef: "feat`head\n```\rnext",
		Flows: []diff.DiffFlow{
			{
				Name:    "Place|Order`x\n```",
				FlowKey: "f1|k\r\n`",
				BC:      "ord|bc\n`",
				Status:  diff.StatusChanged,
				Outcome: choreo.Outcome("ok|out\r`"),
				Added:   1,
			},
		},
		Nodes: []diff.DiffNode{
			{
				Node: choreo.Node{
					ID:           "n1",
					BC:           "ord`bc\n```",
					Kind:         choreo.NodeKind("boundary`k\n"),
					Name:         "Ev`Name\r```",
					BoundaryRole: choreo.BoundaryIntegrationEvent,
					Contract:     "c```v1\n`",
				},
				Status: diff.StatusAdded,
			},
			{
				Node: choreo.Node{
					ID:           "n2",
					BC:           "bil```bc",
					Kind:         choreo.KindBoundary,
					Name:         "Rm`Name",
					BoundaryRole: choreo.BoundaryOutboundACL,
					Contract:     "c`rm```",
				},
				Status: diff.StatusRemoved,
			},
			{
				Node: choreo.Node{
					ID:           "n3",
					BC:           "ship`bc",
					Kind:         choreo.KindBoundary,
					Name:         "Ch`Name",
					BoundaryRole: choreo.BoundaryInboundACL,
					Contract:     "c.v1",
				},
				Status: diff.StatusChanged,
				ChangedFields: []diff.FieldChange{
					{Field: "map`f", Before: "a```b\nc", After: "x`y```z"},
				},
			},
		},
		Edges: []diff.DiffEdge{
			{
				Edge:   choreo.Edge{From: "n1", To: "n2"},
				Status: diff.StatusAdded,
			},
		},
	}

	md, err := diff.RenderMarkdown(d)
	if err != nil {
		t.Fatalf("RenderMarkdown: %v", err)
	}

	// Comparison line must stay on a single line with no raw backticks inside ref spans.
	const compPrefix = "**Comparison:** "
	compIdx := strings.Index(md, compPrefix)
	if compIdx < 0 {
		t.Fatalf("missing comparison line:\n%s", md)
	}
	compLine := md[compIdx:]
	if nl := strings.IndexByte(compLine, '\n'); nl >= 0 {
		compLine = compLine[:nl]
	}
	if strings.Count(compLine, "`") != 4 || strings.Contains(compLine, "```") {
		t.Fatalf("comparison line has unescaped backticks: %q", compLine)
	}

	// Touched Flows table row must remain on one line with 6 unescaped pipe delimiters.
	const flowsHeader = "| :--- | :--- | :--- | :--- | :--- |\n"
	flowsIdx := strings.Index(md, flowsHeader)
	if flowsIdx < 0 {
		t.Fatalf("missing touched flows header:\n%s", md)
	}
	flowsRest := md[flowsIdx+len(flowsHeader):]
	flowsEnd := strings.Index(flowsRest, "\n\n")
	if flowsEnd < 0 {
		t.Fatalf("missing end of touched flows table:\n%s", md)
	}
	flowRows := strings.Split(flowsRest[:flowsEnd], "\n")
	if len(flowRows) != 1 {
		t.Fatalf("expected 1 flow table row, got %d:\n%s", len(flowRows), flowsRest[:flowsEnd])
	}
	unescapedPipes := strings.Count(flowRows[0], "|") - strings.Count(flowRows[0], `\|`)
	if unescapedPipes != 6 {
		t.Fatalf("expected 6 unescaped pipes in flow row, got %d: %q", unescapedPipes, flowRows[0])
	}
	if strings.Contains(flowRows[0], "```") || strings.Count(flowRows[0], "`") != 6 {
		t.Fatalf("flow row has unescaped backticks: %q", flowRows[0])
	}

	// Contract & Node Changes bullets must stay one line per bullet without raw triple backticks.
	const bulletsHeader = "### Contract & Node Changes\n\n"
	bulletsIdx := strings.Index(md, bulletsHeader)
	if bulletsIdx < 0 {
		t.Fatalf("missing bullets section:\n%s", md)
	}
	bulletsRest := md[bulletsIdx+len(bulletsHeader):]
	bulletsEnd := strings.Index(bulletsRest, "\n\n")
	if bulletsEnd < 0 {
		t.Fatalf("missing end of bullets section:\n%s", md)
	}
	bulletLines := strings.Split(bulletsRest[:bulletsEnd], "\n")
	if len(bulletLines) != 3 {
		t.Fatalf("expected 3 bullet lines, got %d:\n%s", len(bulletLines), bulletsRest[:bulletsEnd])
	}
	for i, line := range bulletLines {
		if strings.Contains(line, "`") {
			t.Fatalf("bullet %d contains raw backtick: %q", i, line)
		}
		if !strings.Contains(line, "&#96;") {
			t.Fatalf("bullet %d expected escaped backtick entity: %q", i, line)
		}
	}

	// Mermaid block must stay intact with no raw backticks inside node labels.
	const mermaidOpen = "```mermaid\n"
	mStart := strings.Index(md, mermaidOpen)
	if mStart < 0 {
		t.Fatalf("missing mermaid block:\n%s", md)
	}
	mBody := md[mStart+len(mermaidOpen):]
	mClose := strings.Index(mBody, "\n```")
	if mClose < 0 {
		t.Fatalf("unclosed mermaid block:\n%s", md)
	}
	if strings.Contains(mBody[:mClose], "`") {
		t.Fatalf("mermaid body contains raw backtick:\n%s", mBody[:mClose])
	}
	if !strings.Contains(mBody[:mClose], `n1["ord'bc ''': Ev'Name ''' [+]"]`) {
		t.Fatalf("unexpected sanitized mermaid label:\n%s", mBody[:mClose])
	}
}

func TestCompare_UnmarshalableMetadata(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		val  any
	}{
		{name: "func", val: func() {}},
		{name: "nan", val: math.NaN()},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			base := &choreo.Snapshot{
				Nodes: []choreo.Node{{
					ID:       "orders:command:PlaceOrder:f1:",
					TraceID:  "t1",
					FlowKey:  "f1",
					BC:       "orders",
					Kind:     choreo.KindCommand,
					Name:     "PlaceOrder",
					Outcome:  choreo.OutcomeSucceeded,
					Metadata: map[string]any{"bad": tc.val},
				}},
				Flows: []choreo.Flow{
					{TraceID: "t1", AnchorNodeID: "orders:command:PlaceOrder:f1:", FlowKey: "f1", BC: "orders", Kind: choreo.KindCommand, Name: "PlaceOrder", Outcome: choreo.OutcomeSucceeded},
				},
			}
			head := &choreo.Snapshot{
				Nodes: []choreo.Node{{
					ID:       "orders:command:PlaceOrder:f1:",
					TraceID:  "t1",
					FlowKey:  "f1",
					BC:       "orders",
					Kind:     choreo.KindCommand,
					Name:     "PlaceOrder",
					Outcome:  choreo.OutcomeSucceeded,
					Metadata: map[string]any{"ok": "value"},
				}},
				Flows: []choreo.Flow{
					{TraceID: "t1", AnchorNodeID: "orders:command:PlaceOrder:f1:", FlowKey: "f1", BC: "orders", Kind: choreo.KindCommand, Name: "PlaceOrder", Outcome: choreo.OutcomeSucceeded},
				},
			}
			if _, err := diff.Compare(base, head); err == nil {
				t.Fatalf("expected Compare error for unmarshalable %s base metadata", tc.name)
			}
			if _, err := diff.Compare(head, base); err == nil {
				t.Fatalf("expected Compare error for unmarshalable %s head metadata", tc.name)
			}
			if _, err := diff.Compare(base, head, diff.WithStructural()); err != nil {
				t.Fatalf("expected WithStructural Compare to skip %s metadata, got %v", tc.name, err)
			}
		})
	}
}

func TestCompare_StructuralBoundaryIntegrationEventName(t *testing.T) {
	t.Parallel()

	const contractID = "ordering.integration.order_placed.v1"

	compileSpec := func(t *testing.T, contractBlock string) *choreo.Snapshot {
		t.Helper()
		src := `context ordering {
  ` + contractBlock + `

  event OrderPlaced v1
  command PlaceOrder {
    emits OrderPlaced
  }
  actor Customer {
    dispatches PlaceOrder
  }
  on OrderPlaced {
    publishes ` + contractID + ` via "OrderPlaced Outbound ACL"
  }
}

context billing {
  projection invoice_summaries {
    table "billing.invoice_summaries"
    operation "upsert"
    on InvoiceDrafted
  }
  event InvoiceDrafted v1
  command DraftInvoice {
    emits InvoiceDrafted
  }
  policy OrderPlacedPolicy {
    on contract ` + contractID + ` via "OrderPlaced Inbound ACL" {
      dispatches DraftInvoice
    }
  }
}

scenario "place-order" {
  step ordering.PlaceOrder by Customer
}
`
		f, diags := spec.ParseFile("test.choreo", []byte(src))
		for i := range diags {
			if diags[i].Severity == spec.SeverityError {
				t.Fatalf("spec error: %s", diags[i].String())
			}
		}
		ws := spec.MergeFiles(".", f)
		snap, err := spec.CompileSnapshot(ws)
		if err != nil {
			t.Fatalf("CompileSnapshot: %v", err)
		}
		return snap
	}

	buildLiveTrace := func(t *testing.T, ieName, projOp string) *choreo.Snapshot {
		t.Helper()
		snap, err := choreo.Canonicalize([]choreo.RawNode{
			{ID: "c1", TraceID: "t1", FlowKey: "place-order", Actor: "Customer", BC: "ordering", Kind: choreo.KindCommand, Name: "PlaceOrder", Outcome: choreo.OutcomeSucceeded},
			{ID: "e1", ParentID: "c1", TraceID: "t1", FlowKey: "place-order", BC: "ordering", Kind: choreo.KindEvent, Name: "OrderPlaced", Outcome: choreo.OutcomeSucceeded, Metadata: map[string]any{"eventVersion": 1}},
			{ID: "o1", ParentID: "e1", TraceID: "t1", FlowKey: "place-order", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryOutboundACL, Name: "OrderPlaced Outbound ACL", Contract: contractID, Outcome: choreo.OutcomeSucceeded},
			{ID: "i1", ParentID: "o1", TraceID: "t1", FlowKey: "place-order", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryIntegrationEvent, Name: ieName, Contract: contractID, Outcome: choreo.OutcomeSucceeded},
			{ID: "a1", ParentID: "i1", TraceID: "t1", FlowKey: "place-order", BC: "billing", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryInboundACL, Name: "OrderPlaced Inbound ACL", Contract: contractID, Outcome: choreo.OutcomeSucceeded},
			{ID: "pol1", ParentID: "a1", TraceID: "t1", FlowKey: "place-order", BC: "billing", Kind: choreo.KindPolicy, Name: "OrderPlacedPolicy", Outcome: choreo.OutcomeSucceeded},
			{ID: "c2", ParentID: "pol1", TraceID: "t1", FlowKey: "place-order", BC: "billing", Kind: choreo.KindCommand, Name: "DraftInvoice", Outcome: choreo.OutcomeSucceeded},
			{ID: "e2", ParentID: "c2", TraceID: "t1", FlowKey: "place-order", BC: "billing", Kind: choreo.KindEvent, Name: "InvoiceDrafted", Outcome: choreo.OutcomeSucceeded, Metadata: map[string]any{"eventVersion": 1}},
			{ID: "p1", ParentID: "e2", TraceID: "t1", FlowKey: "place-order", BC: "billing", Kind: choreo.KindProjection, Name: "invoice_summaries", ReadModel: "billing.invoice_summaries", Operation: projOp, Delivery: choreo.DeliveryInline, Outcome: choreo.OutcomeSucceeded},
		})
		if err != nil {
			t.Fatalf("Canonicalize live trace: %v", err)
		}
		return snap
	}

	cases := []struct {
		name          string
		contractBlock string
		wantSpecName  string
	}{
		{
			name:          "default display name",
			contractBlock: "contract " + contractID,
			wantSpecName:  "OrderPlaced v1",
		},
		{
			name:          "custom display name",
			contractBlock: "contract " + contractID + ` { name "Order Placed (Custom)" }`,
			wantSpecName:  "Order Placed (Custom)",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			compiled := compileSpec(t, tc.contractBlock)
			var sawSpecIE bool
			for i := range compiled.Nodes {
				n := &compiled.Nodes[i]
				if n.Kind == choreo.KindBoundary && n.BoundaryRole == choreo.BoundaryIntegrationEvent {
					sawSpecIE = true
					if n.Name != tc.wantSpecName {
						t.Fatalf("compiled BoundaryIntegrationEvent.Name = %q, want %q", n.Name, tc.wantSpecName)
					}
				}
			}
			if !sawSpecIE {
				t.Fatal("compiled spec missing BoundaryIntegrationEvent node")
			}
			live := buildLiveTrace(t, contractID, "upsert")

			d, err := diff.Compare(compiled, live, diff.WithStructural())
			if err != nil {
				t.Fatalf("Compare structural: %v", err)
			}
			s := d.Summary
			if s.AddedNodes != 0 || s.RemovedNodes != 0 || s.ChangedNodes != 0 ||
				s.AddedEdges != 0 || s.RemovedEdges != 0 || s.TouchedFlows != 0 {
				t.Fatalf("expected empty structural diff, got summary=%+v nodes=%+v", s, d.Nodes)
			}

			// Symmetric comparison (live as base, compiled as head) must also yield empty diff.
			rev, err := diff.Compare(live, compiled, diff.WithStructural())
			if err != nil {
				t.Fatalf("Compare structural reverse: %v", err)
			}
			rs := rev.Summary
			if rs.AddedNodes != 0 || rs.RemovedNodes != 0 || rs.ChangedNodes != 0 ||
				rs.AddedEdges != 0 || rs.RemovedEdges != 0 || rs.TouchedFlows != 0 {
				t.Fatalf("expected empty reverse structural diff, got summary=%+v", rs)
			}

			// Genuine downstream drift beneath the integration event must still be surfaced.
			driftedLive := buildLiveTrace(t, contractID, "insert")
			drifted, err := diff.Compare(compiled, driftedLive, diff.WithStructural())
			if err != nil {
				t.Fatalf("Compare structural drifted: %v", err)
			}
			if drifted.Summary.AddedNodes != 0 || drifted.Summary.RemovedNodes != 0 ||
				drifted.Summary.ChangedNodes != 1 || drifted.Summary.TouchedFlows != 1 {
				t.Fatalf("expected 1 changed downstream projection node, got %+v", drifted.Summary)
			}
			var sawOpChange bool
			for i := range drifted.Nodes {
				n := &drifted.Nodes[i]
				if n.Name == "invoice_summaries" && n.Status == diff.StatusChanged {
					for _, fc := range n.ChangedFields {
						if fc.Field == "operation" && fc.Before == "upsert" && fc.After == "insert" {
							sawOpChange = true
						}
					}
				}
			}
			if !sawOpChange {
				t.Fatalf("expected operation upsert->insert change on invoice_summaries, got %+v", drifted.Nodes)
			}
		})
	}

	t.Run("non-structural diff still reports BoundaryIntegrationEvent name changes", func(t *testing.T) {
		t.Parallel()
		specDefault := compileSpec(t, "contract "+contractID)
		specCustom := compileSpec(t, "contract "+contractID+` { name "Order Placed (Custom)" }`)

		d, err := diff.Compare(specDefault, specCustom)
		if err != nil {
			t.Fatalf("Compare non-structural: %v", err)
		}
		// Non-structural diff must NOT silently ignore display name changes on BoundaryIntegrationEvent.
		if d.Summary.AddedNodes == 0 && d.Summary.RemovedNodes == 0 && d.Summary.ChangedNodes == 0 {
			t.Fatalf("non-structural diff hid BoundaryIntegrationEvent name change: %+v", d.Summary)
		}
		// Directly compare two matched BoundaryIntegrationEvent nodes with identical IDs and different Name fields.
		baseSnap := &choreo.Snapshot{
			Nodes: []choreo.Node{{
				ID:           "ordering:boundary:shared:f1:" + contractID,
				TraceID:      "t1",
				FlowKey:      "f1",
				BC:           "ordering",
				Kind:         choreo.KindBoundary,
				BoundaryRole: choreo.BoundaryIntegrationEvent,
				Contract:     contractID,
				Name:         "OrderPlaced v1",
				Outcome:      choreo.OutcomeSucceeded,
			}},
			Flows: []choreo.Flow{{
				TraceID:      "t1",
				AnchorNodeID: "ordering:boundary:shared:f1:" + contractID,
				FlowKey:      "f1",
				BC:           "ordering",
				Kind:         choreo.KindBoundary,
				Name:         "OrderPlaced v1",
				Outcome:      choreo.OutcomeSucceeded,
			}},
		}
		headSnap := &choreo.Snapshot{
			Nodes: []choreo.Node{{
				ID:           "ordering:boundary:shared:f1:" + contractID,
				TraceID:      "t1",
				FlowKey:      "f1",
				BC:           "ordering",
				Kind:         choreo.KindBoundary,
				BoundaryRole: choreo.BoundaryIntegrationEvent,
				Contract:     contractID,
				Name:         "Order Placed (Custom)",
				Outcome:      choreo.OutcomeSucceeded,
			}},
			Flows: []choreo.Flow{{
				TraceID:      "t1",
				AnchorNodeID: "ordering:boundary:shared:f1:" + contractID,
				FlowKey:      "f1",
				BC:           "ordering",
				Kind:         choreo.KindBoundary,
				Name:         "Order Placed (Custom)",
				Outcome:      choreo.OutcomeSucceeded,
			}},
		}
		matchedDiff, err := diff.Compare(baseSnap, headSnap)
		if err != nil {
			t.Fatalf("Compare matched non-structural: %v", err)
		}
		if matchedDiff.Summary.ChangedNodes != 1 || len(matchedDiff.Nodes[0].ChangedFields) != 1 ||
			matchedDiff.Nodes[0].ChangedFields[0].Field != "name" {
			t.Fatalf("expected non-structural name FieldChange, got summary=%+v nodes=%+v", matchedDiff.Summary, matchedDiff.Nodes)
		}
	})

	t.Run("flow anchored on remapped BoundaryIntegrationEvent stays unchanged", func(t *testing.T) {
		t.Parallel()
		baseSnap, err := choreo.Canonicalize([]choreo.RawNode{
			{ID: "i1", TraceID: "t1", FlowKey: "pub", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryIntegrationEvent, Name: "Order Placed (Custom)", Contract: contractID, Outcome: choreo.OutcomeSucceeded},
		})
		if err != nil {
			t.Fatalf("Canonicalize base: %v", err)
		}
		headSnap, err := choreo.Canonicalize([]choreo.RawNode{
			{ID: "i1", TraceID: "t1", FlowKey: "pub", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryIntegrationEvent, Name: contractID, Contract: contractID, Outcome: choreo.OutcomeSucceeded},
		})
		if err != nil {
			t.Fatalf("Canonicalize head: %v", err)
		}
		d, err := diff.Compare(baseSnap, headSnap, diff.WithStructural())
		if err != nil {
			t.Fatalf("Compare: %v", err)
		}
		if d.Summary.AddedNodes != 0 || d.Summary.RemovedNodes != 0 || d.Summary.ChangedNodes != 0 || d.Summary.TouchedFlows != 0 {
			t.Fatalf("expected flow anchored on remapped BoundaryIntegrationEvent to stay unchanged, got summary=%+v flows=%+v", d.Summary, d.Flows)
		}
	})

	t.Run("ambiguous duplicate BoundaryIntegrationEvent nodes are not mis-paired", func(t *testing.T) {
		t.Parallel()
		baseSnap, err := choreo.Canonicalize([]choreo.RawNode{
			{ID: "i1", TraceID: "t1", FlowKey: "pub", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryIntegrationEvent, Name: "OrderPlaced Alias A", Contract: contractID, Outcome: choreo.OutcomeSucceeded},
			{ID: "i2", TraceID: "t1", FlowKey: "pub", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryIntegrationEvent, Name: "OrderPlaced Alias B", Contract: contractID, Outcome: choreo.OutcomeSucceeded},
		})
		if err != nil {
			t.Fatalf("Canonicalize base: %v", err)
		}
		headSnap, err := choreo.Canonicalize([]choreo.RawNode{
			{ID: "i1", TraceID: "t1", FlowKey: "pub", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryIntegrationEvent, Name: contractID, Contract: contractID, Outcome: choreo.OutcomeSucceeded},
		})
		if err != nil {
			t.Fatalf("Canonicalize head: %v", err)
		}
		d, err := diff.Compare(baseSnap, headSnap, diff.WithStructural())
		if err != nil {
			t.Fatalf("Compare: %v", err)
		}
		if d.Summary.AddedNodes != 1 || d.Summary.RemovedNodes != 2 || d.Summary.ChangedNodes != 0 || d.Summary.UnchangedNodes != 0 {
			t.Fatalf("expected ambiguous boundaries not to pair, got %+v", d.Summary)
		}
	})
}

func TestCompare_StructuralBoundaryIntegrationEventName_MultiHop(t *testing.T) {
	t.Parallel()

	const (
		hop1Contract = "ordering.integration.order_placed.v1"
		hop2Contract = "billing.integration.invoice_drafted.v1"
		hop2Renamed  = "billing.integration.invoice_finalized.v1"
	)

	compileMultiHopSpec := func(t *testing.T, hop1NameClause, hop2NameClause string) *choreo.Snapshot {
		t.Helper()
		src := `context ordering {
  contract ` + hop1Contract + hop1NameClause + `

  event OrderPlaced v1
  command PlaceOrder {
    emits OrderPlaced
  }
  actor Customer {
    dispatches PlaceOrder
  }
  on OrderPlaced {
    publishes ` + hop1Contract + ` via "OrderPlaced Outbound ACL"
  }
}

context billing {
  contract ` + hop2Contract + hop2NameClause + `

  event InvoiceDrafted v1
  command DraftInvoice {
    emits InvoiceDrafted
  }
  policy OrderPlacedPolicy {
    on contract ` + hop1Contract + ` via "OrderPlaced Inbound ACL" {
      dispatches DraftInvoice
    }
  }
  on InvoiceDrafted {
    publishes ` + hop2Contract + ` via "InvoiceDrafted Outbound ACL"
  }
}

context shipping {
  projection shipment_summaries {
    table "shipping.shipment_summaries"
    operation "upsert"
    on ShipmentScheduled
  }
  event ShipmentScheduled v1
  command ScheduleShipment {
    emits ShipmentScheduled
  }
  policy InvoiceDraftedPolicy {
    on contract ` + hop2Contract + ` via "InvoiceDrafted Inbound ACL" {
      dispatches ScheduleShipment
    }
  }
}

scenario "place-order" {
  step ordering.PlaceOrder by Customer
}
`
		f, diags := spec.ParseFile("multihop.choreo", []byte(src))
		for i := range diags {
			if diags[i].Severity == spec.SeverityError {
				t.Fatalf("spec error: %s", diags[i].String())
			}
		}
		ws := spec.MergeFiles(".", f)
		snap, err := spec.CompileSnapshot(ws)
		if err != nil {
			t.Fatalf("CompileSnapshot: %v", err)
		}
		return snap
	}

	buildMultiHopLiveTrace := func(t *testing.T, hop1Name, hop2Name, hop2ContractID, projOp string) *choreo.Snapshot {
		t.Helper()
		snap, err := choreo.Canonicalize([]choreo.RawNode{
			{ID: "c1", TraceID: "t1", FlowKey: "place-order", Actor: "Customer", BC: "ordering", Kind: choreo.KindCommand, Name: "PlaceOrder", Outcome: choreo.OutcomeSucceeded},
			{ID: "e1", ParentID: "c1", TraceID: "t1", FlowKey: "place-order", BC: "ordering", Kind: choreo.KindEvent, Name: "OrderPlaced", Outcome: choreo.OutcomeSucceeded, Metadata: map[string]any{"eventVersion": 1}},
			{ID: "o1", ParentID: "e1", TraceID: "t1", FlowKey: "place-order", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryOutboundACL, Name: "OrderPlaced Outbound ACL", Contract: hop1Contract, Outcome: choreo.OutcomeSucceeded},
			{ID: "i1", ParentID: "o1", TraceID: "t1", FlowKey: "place-order", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryIntegrationEvent, Name: hop1Name, Contract: hop1Contract, Outcome: choreo.OutcomeSucceeded},
			{ID: "a1", ParentID: "i1", TraceID: "t1", FlowKey: "place-order", BC: "billing", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryInboundACL, Name: "OrderPlaced Inbound ACL", Contract: hop1Contract, Outcome: choreo.OutcomeSucceeded},
			{ID: "pol1", ParentID: "a1", TraceID: "t1", FlowKey: "place-order", BC: "billing", Kind: choreo.KindPolicy, Name: "OrderPlacedPolicy", Outcome: choreo.OutcomeSucceeded},
			{ID: "c2", ParentID: "pol1", TraceID: "t1", FlowKey: "place-order", BC: "billing", Kind: choreo.KindCommand, Name: "DraftInvoice", Outcome: choreo.OutcomeSucceeded},
			{ID: "e2", ParentID: "c2", TraceID: "t1", FlowKey: "place-order", BC: "billing", Kind: choreo.KindEvent, Name: "InvoiceDrafted", Outcome: choreo.OutcomeSucceeded, Metadata: map[string]any{"eventVersion": 1}},
			{ID: "o2", ParentID: "e2", TraceID: "t1", FlowKey: "place-order", BC: "billing", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryOutboundACL, Name: "InvoiceDrafted Outbound ACL", Contract: hop2ContractID, Outcome: choreo.OutcomeSucceeded},
			{ID: "i2", ParentID: "o2", TraceID: "t1", FlowKey: "place-order", BC: "billing", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryIntegrationEvent, Name: hop2Name, Contract: hop2ContractID, Outcome: choreo.OutcomeSucceeded},
			{ID: "a2", ParentID: "i2", TraceID: "t1", FlowKey: "place-order", BC: "shipping", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryInboundACL, Name: "InvoiceDrafted Inbound ACL", Contract: hop2ContractID, Outcome: choreo.OutcomeSucceeded},
			{ID: "pol2", ParentID: "a2", TraceID: "t1", FlowKey: "place-order", BC: "shipping", Kind: choreo.KindPolicy, Name: "InvoiceDraftedPolicy", Outcome: choreo.OutcomeSucceeded},
			{ID: "c3", ParentID: "pol2", TraceID: "t1", FlowKey: "place-order", BC: "shipping", Kind: choreo.KindCommand, Name: "ScheduleShipment", Outcome: choreo.OutcomeSucceeded},
			{ID: "e3", ParentID: "c3", TraceID: "t1", FlowKey: "place-order", BC: "shipping", Kind: choreo.KindEvent, Name: "ShipmentScheduled", Outcome: choreo.OutcomeSucceeded, Metadata: map[string]any{"eventVersion": 1}},
			{ID: "p1", ParentID: "e3", TraceID: "t1", FlowKey: "place-order", BC: "shipping", Kind: choreo.KindProjection, Name: "shipment_summaries", ReadModel: "shipping.shipment_summaries", Operation: projOp, Delivery: choreo.DeliveryInline, Outcome: choreo.OutcomeSucceeded},
		})
		if err != nil {
			t.Fatalf("Canonicalize multi-hop live trace: %v", err)
		}
		return snap
	}

	compiled := compileMultiHopSpec(t, ` { name "Order Placed (Spec)" }`, ` { name "Invoice Drafted (Spec)" }`)

	// Sanity check that both hops compiled with display names distinct from the live contract IDs.
	ieNames := make(map[string]string)
	for i := range compiled.Nodes {
		n := &compiled.Nodes[i]
		if n.Kind == choreo.KindBoundary && n.BoundaryRole == choreo.BoundaryIntegrationEvent {
			ieNames[n.Contract] = n.Name
		}
	}
	if ieNames[hop1Contract] != "Order Placed (Spec)" || ieNames[hop2Contract] != "Invoice Drafted (Spec)" {
		t.Fatalf("unexpected compiled BoundaryIntegrationEvent names: %+v", ieNames)
	}

	t.Run("matching two-hop flow with differing boundary names yields empty diff", func(t *testing.T) {
		t.Parallel()
		live := buildMultiHopLiveTrace(t, hop1Contract, hop2Contract, hop2Contract, "upsert")

		d, err := diff.Compare(compiled, live, diff.WithStructural())
		if err != nil {
			t.Fatalf("Compare structural: %v", err)
		}
		s := d.Summary
		if s.AddedNodes != 0 || s.RemovedNodes != 0 || s.ChangedNodes != 0 ||
			s.AddedEdges != 0 || s.RemovedEdges != 0 || s.TouchedFlows != 0 {
			t.Fatalf("expected empty two-hop structural diff, got summary=%+v nodes=%+v edges=%+v", s, d.Nodes, d.Edges)
		}

		// Reverse direction must also yield an empty structural diff.
		rev, err := diff.Compare(live, compiled, diff.WithStructural())
		if err != nil {
			t.Fatalf("Compare structural reverse: %v", err)
		}
		rs := rev.Summary
		if rs.AddedNodes != 0 || rs.RemovedNodes != 0 || rs.ChangedNodes != 0 ||
			rs.AddedEdges != 0 || rs.RemovedEdges != 0 || rs.TouchedFlows != 0 {
			t.Fatalf("expected empty reverse two-hop structural diff, got summary=%+v nodes=%+v edges=%+v", rs, rev.Nodes, rev.Edges)
		}
	})

	t.Run("semantic field drift downstream of hop 2 is still detected", func(t *testing.T) {
		t.Parallel()
		live := buildMultiHopLiveTrace(t, "Order Placed (Live)", "Invoice Drafted (Live)", hop2Contract, "insert")

		d, err := diff.Compare(compiled, live, diff.WithStructural())
		if err != nil {
			t.Fatalf("Compare structural drifted: %v", err)
		}
		s := d.Summary
		if s.AddedNodes != 0 || s.RemovedNodes != 0 || s.ChangedNodes != 1 ||
			s.AddedEdges != 0 || s.RemovedEdges != 0 || s.TouchedFlows != 1 {
			t.Fatalf("expected 1 changed downstream projection node with 0 structural churn, got summary=%+v nodes=%+v", s, d.Nodes)
		}
		var sawOpChange bool
		for i := range d.Nodes {
			n := &d.Nodes[i]
			if n.Name == "shipment_summaries" && n.Status == diff.StatusChanged {
				for _, fc := range n.ChangedFields {
					if fc.Field == "operation" && fc.Before == "upsert" && fc.After == "insert" {
						sawOpChange = true
					}
				}
			}
		}
		if !sawOpChange {
			t.Fatalf("expected operation upsert->insert change on shipment_summaries, got %+v", d.Nodes)
		}
	})

	t.Run("structural contract change on hop 2 is still detected", func(t *testing.T) {
		t.Parallel()
		live := buildMultiHopLiveTrace(t, "Order Placed (Live)", "Invoice Finalized (Live)", hop2Renamed, "upsert")

		d, err := diff.Compare(compiled, live, diff.WithStructural())
		if err != nil {
			t.Fatalf("Compare structural hop2 contract change: %v", err)
		}
		s := d.Summary
		// All 7 nodes from OutboundACL on hop 2 through shipment_summaries must be reported removed+added.
		if s.AddedNodes != 7 || s.RemovedNodes != 7 || s.ChangedNodes != 0 ||
			s.AddedEdges == 0 || s.RemovedEdges == 0 || s.TouchedFlows != 1 {
			t.Fatalf("expected hop 2 contract change to report +7/-7 nodes and edge diffs, got summary=%+v nodes=%+v", s, d.Nodes)
		}
	})
}
