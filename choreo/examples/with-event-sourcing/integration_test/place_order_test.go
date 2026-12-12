//go:build integration

package integration_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"uuid"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/choreo/diff"
	orderingdomain "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/ordering/domain"
	orderingevents "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/ordering/public/events"
	"eventsalsa.dev/choreo/viewer"
)

func TestPlaceOrder(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	rec := choreo.NewRecorder()
	app := startTracedApp(ctx, t, rec)
	client := app.server.Client()

	var ranFulfilled, ranDeclined, ranRejected bool

	t.Run("fulfills paid order", func(t *testing.T) {
		ranFulfilled = true
		orderID := "ord-" + uuid.New().String()[:8]
		dispatchOrderHTTP(ctx, t, client, app.server.URL, "happy-order", orderID, "cust-42", true)
		awaitOrderStatus(ctx, t, app.orderingQueries, orderID, orderingdomain.StatusFulfillmentRequested)
		awaitOrderIntegrationEvent(ctx, t, app.fulfilledCh, &orderingevents.FulfillmentRequested{}, orderID)

		// Verify cross-module Watermill trace propagation preserved scenario flow key, ACLs, and policy chain.
		assertFlowNodes(t, rec, "happy-order", []string{
			"PlaceOrder",
			"OrderPlaced",
			"OrderPlaced Outbound ACL",
			"OrderPlaced v1",
			"OrderPlaced Inbound ACL",
			"CollectionPolicy",
			"CollectPayment",
			"PaymentCaptured",
			"PaymentCaptured Outbound ACL",
			"PaymentCaptured v1",
			"PaymentCaptured Inbound ACL",
			"PaymentPolicy",
			"ConfirmOrder",
			"FulfillmentPolicy",
			"RequestFulfillment",
			"FulfillmentRequested",
			"FulfillmentRequested Outbound ACL",
			"FulfillmentRequested v1",
		})
	})

	t.Run("cancels order when payment is declined", func(t *testing.T) {
		ranDeclined = true
		orderID := "ord-" + uuid.New().String()[:8]
		dispatchOrderHTTP(ctx, t, client, app.server.URL, "declined-payment", orderID, "cust-declined", true)
		awaitOrderStatus(ctx, t, app.orderingQueries, orderID, orderingdomain.StatusCanceled)
		awaitOrderIntegrationEvent(ctx, t, app.canceledCh, &orderingevents.OrderCanceled{}, orderID)

		assertFlowNodes(t, rec, "declined-payment", []string{
			"PlaceOrder",
			"PaymentDeclined",
			"PaymentDeclined Outbound ACL",
			"PaymentDeclined v1",
			"PaymentDeclined Inbound ACL",
			"PaymentPolicy",
			"CancelOrder",
			"OrderCanceled Outbound ACL",
			"OrderCanceled v1",
		})
	})

	t.Run("rejects empty order", func(t *testing.T) {
		ranRejected = true
		orderID := "ord-" + uuid.New().String()[:8]
		dispatchOrderHTTP(ctx, t, client, app.server.URL, "empty-order-rejected", orderID, "cust-7", false)
	})

	app.Stop(t)

	if t.Failed() || !ranFulfilled || !ranDeclined || !ranRejected {
		return
	}

	snapHead, err := rec.Compile()
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	verifyFullSnapshot(t, snapHead)

	snapBase := buildBaselineSnapshot(t, rec.RawNodes())
	d, err := diff.Compare(snapBase, snapHead, diff.WithRefs("main", "feat/fulfillment"))
	if err != nil {
		t.Fatalf("diff.Compare: %v", err)
	}
	if d.Summary.AddedNodes == 0 || d.Summary.RemovedNodes != 0 || d.Summary.TouchedFlows == 0 {
		t.Fatalf("expected pure-additive PR diff summary, got %+v", d.Summary)
	}
	if err := diff.Check(d, diff.CheckConfig{FailOnRemovedContracts: true}); err != nil {
		t.Fatalf("diff.Check: %v", err)
	}

	outDir := strings.TrimSpace(os.Getenv("CHOREO_ARTIFACT_DIR"))
	if outDir == "" {
		outDir = t.TempDir()
	}
	writeChoreoArtifacts(t, outDir, snapHead, d)
}

func assertFlowNodes(t *testing.T, rec *choreo.Recorder, flowKey string, wantNames []string) {
	t.Helper()

	snap, err := rec.Compile()
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	seen := make(map[string]bool)
	for _, n := range snap.Nodes {
		if n.FlowKey == flowKey {
			seen[n.Name] = true
		}
	}
	for _, name := range wantNames {
		if !seen[name] {
			t.Fatalf("flow %q missing expected step %q", flowKey, name)
		}
	}
}

func verifyFullSnapshot(t *testing.T, snap *choreo.Snapshot) {
	t.Helper()

	wantNodes := map[string]bool{
		"CreateOrder":                       false,
		"AddOrderItem":                      false,
		"PlaceOrder":                        false,
		"OrderPlaced":                       false,
		"OrderPlaced Outbound ACL":          false,
		"OrderPlaced v1":                    false,
		"OrderPlaced Inbound ACL":           false,
		"OrderConfirmed Outbound ACL":       false,
		"OrderConfirmed v1":                 false,
		"OrderCanceled Outbound ACL":        false,
		"OrderCanceled v1":                  false,
		"FulfillmentRequested Outbound ACL": false,
		"FulfillmentRequested v1":           false,
		"CollectionPolicy":                  false,
		"CollectPayment":                    false,
		"PaymentCaptured":                   false,
		"PaymentCaptured Outbound ACL":      false,
		"PaymentCaptured v1":                false,
		"PaymentCaptured Inbound ACL":       false,
		"PaymentDeclined":                   false,
		"PaymentDeclined Outbound ACL":      false,
		"PaymentDeclined v1":                false,
		"PaymentDeclined Inbound ACL":       false,
		"PaymentPolicy":                     false,
		"ConfirmOrder":                      false,
		"CancelOrder":                       false,
		"FulfillmentPolicy":                 false,
		"RequestFulfillment":                false,
		"FulfillmentRequested":              false,
		"ordering_order_summaries":          false,
	}

	var sawOutboundACL, sawInboundACL, sawIntegrationEvent bool
	publicCommands := map[string]bool{}
	for _, n := range snap.Nodes {
		if n.Kind == "endpoint" {
			t.Fatalf("unexpected legacy endpoint node: %+v", n)
		}
		if _, hasEP := n.Metadata["entrypoint"]; hasEP {
			t.Fatalf("unexpected HTTP entrypoint metadata on choreography node: %+v", n)
		}
		if _, ok := wantNodes[n.Name]; ok {
			wantNodes[n.Name] = true
		}
		if n.PublicCommand {
			publicCommands[n.Name] = true
		}
		switch n.BoundaryRole {
		case choreo.BoundaryOutboundACL:
			sawOutboundACL = true
		case choreo.BoundaryInboundACL:
			sawInboundACL = true
		case choreo.BoundaryIntegrationEvent:
			sawIntegrationEvent = true
		default:
		}
	}
	for name, seen := range wantNodes {
		if !seen {
			t.Fatalf("missing expected choreography node %q", name)
		}
	}
	for _, wantRoot := range []string{"CreateOrder", "AddOrderItem", "PlaceOrder"} {
		if !publicCommands[wantRoot] {
			t.Fatalf("expected public root command %q (got %+v)", wantRoot, publicCommands)
		}
	}
	if !sawOutboundACL || !sawInboundACL || !sawIntegrationEvent {
		t.Fatalf("expected outbound-acl (%v), inbound-acl (%v), and integration-event (%v) boundary nodes",
			sawOutboundACL, sawInboundACL, sawIntegrationEvent)
	}
	if len(snap.Flows) != 8 {
		t.Fatalf("expected 8 command-rooted flows across 3 scenarios, got %d (%+v)", len(snap.Flows), snap.Flows)
	}

	seenFlowKeys := map[string]bool{}
	var sawRejected bool
	for _, f := range snap.Flows {
		seenFlowKeys[f.FlowKey] = true
		if f.FlowKey == "empty-order-rejected" && f.Outcome == choreo.OutcomeRejected {
			sawRejected = true
		}
	}
	for _, key := range []string{"happy-order", "declined-payment", "empty-order-rejected"} {
		if !seenFlowKeys[key] {
			t.Fatalf("missing flow key %q in %+v", key, snap.Flows)
		}
	}
	if !sawRejected {
		t.Fatalf("expected rejected flow in empty-order-rejected scenario: %+v", snap.Flows)
	}
}

func buildBaselineSnapshot(t *testing.T, raw []choreo.RawNode) *choreo.Snapshot {
	t.Helper()

	dropped := map[string]bool{}
	changed := true
	for changed {
		changed = false
		for i := range raw {
			n := &raw[i]
			if dropped[n.ID] {
				continue
			}
			if (n.FlowKey == "empty-order-rejected" && n.Name == "PlaceOrder") ||
				n.Name == "FulfillmentPolicy" ||
				n.Name == "RequestFulfillment" ||
				n.Name == "FulfillmentRequested" ||
				n.Name == "FulfillmentRequested Outbound ACL" ||
				n.Name == "FulfillmentRequested v1" ||
				dropped[n.ParentID] {
				dropped[n.ID] = true
				changed = true
			}
		}
	}
	rawBase := make([]choreo.RawNode, 0, len(raw))
	for i := range raw {
		if !dropped[raw[i].ID] {
			rawBase = append(rawBase, raw[i])
		}
	}
	snapBase, err := choreo.Canonicalize(rawBase)
	if err != nil {
		t.Fatalf("Canonicalize baseline: %v", err)
	}
	return snapBase
}

func writeChoreoArtifacts(
	t *testing.T,
	outDir string,
	snapHead *choreo.Snapshot,
	d *diff.ChoreographyDiff,
) {
	t.Helper()

	if err := choreo.WriteSnapshotFile(filepath.Join(outDir, "choreography-trace.json"), snapHead); err != nil {
		t.Fatalf("WriteSnapshotFile: %v", err)
	}
	if err := viewer.RenderSnapshotFile(
		filepath.Join(outDir, "choreography-map.html"),
		snapHead,
		viewer.Options{BundleAssets: true},
	); err != nil {
		t.Fatalf("RenderSnapshotFile: %v", err)
	}
	if err := diff.WriteDiffFile(filepath.Join(outDir, "choreography-diff.json"), d); err != nil {
		t.Fatalf("WriteDiffFile: %v", err)
	}
	// #nosec G304 -- test artifact dir
	//nolint:gosec // G304: test artifact dir
	if err := os.WriteFile(filepath.Join(outDir, "choreography-diff.md"), []byte(diff.RenderMarkdown(d)), 0o600); err != nil {
		t.Fatalf("WriteFile diff.md: %v", err)
	}
	if err := viewer.RenderDiffFile(
		filepath.Join(outDir, "choreography-diff.html"),
		d,
		viewer.Options{BundleAssets: true},
	); err != nil {
		t.Fatalf("RenderDiffFile: %v", err)
	}
}
