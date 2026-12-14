package spec_test

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/choreo/spec"
)

func TestSpec_ProjectionOnAndReactorRoundTripCompileAndVerify(t *testing.T) {
	t.Parallel()

	orderingSrc := `actor Customer

context ordering {
  aggregate Order

  contract ordering.integration.order_placed.v1 {
    name "OrderPlaced v1"
  }

  projection OrderSummary {
    table "ordering.order_summaries"
    delivery inline
    operation "upsert"
    on OrderPlaced
  }

  projection AsyncAnalytics {
    table "ordering.async_analytics"
    delivery async
    on OrderPlaced, OrderCancelled
  }

  event OrderPlaced v1 {
    aggregate Order
  }

  event OrderCancelled v1 {
    aggregate Order
  }

  event AuditLogged v1 {
    aggregate Order
  }

  command PlaceOrder public by Customer {
    aggregate Order
    emits OrderPlaced
  }

  command CancelOrder {
    aggregate Order
    emits OrderCancelled
  }

  command RecordAudit {
    aggregate Order
    emits AuditLogged
  }

  reactor OrderRelay {
    on OrderPlaced {
      publishes ordering.integration.order_placed.v1 via "OrderPlaced Outbound ACL"
      triggers EscalateOrderPolicy
    }
  }

  reactor OrderNotifier {
    on OrderCancelled {
      dispatches RecordAudit
    }
  }

  policy EscalateOrderPolicy {
    dispatches CancelOrder
  }
}

scenario "place-order" {
  flow ordering.PlaceOrder by Customer -> succeeded {
    reaches ordering.OrderPlaced, ordering.OrderCancelled, ordering.AuditLogged
    publishes ordering.integration.order_placed.v1
  }
}
`

	f, diags := spec.ParseFile("ordering.choreo", []byte(orderingSrc))
	for _, d := range diags {
		if d.Severity == spec.SeverityError {
			t.Fatalf("unexpected parse errors: %+v", diags)
		}
	}

	formatted, fmtErr := spec.FormatSource("ordering.choreo", []byte(orderingSrc))
	if fmtErr != nil {
		t.Fatalf("FormatSource: %v", fmtErr)
	}
	if !strings.Contains(string(formatted), "reactor OrderRelay {") ||
		!strings.Contains(string(formatted), "reactor OrderNotifier {") ||
		!strings.Contains(string(formatted), "on OrderPlaced, OrderCancelled") {
		t.Fatalf("formatted spec missing expected reactor/projection syntax:\n%s", formatted)
	}
	formattedAgain, err := spec.FormatSource("ordering.choreo", formatted)
	if err != nil {
		t.Fatalf("FormatSource second pass: %v", err)
	}
	if !bytes.Equal(formatted, formattedAgain) {
		t.Fatalf("formatter not idempotent:\nfirst:\n%s\nsecond:\n%s", formatted, formattedAgain)
	}

	ws := spec.MergeFiles("", f)
	snap, err := spec.CompileSnapshot(ws)
	if err != nil {
		t.Fatalf("CompileSnapshot: %v", err)
	}

	byKindName := make(map[string]choreo.Node, len(snap.Nodes))
	for _, n := range snap.Nodes {
		byKindName[string(n.Kind)+":"+n.Name] = n
	}

	inlineProj, ok := byKindName["projection:OrderSummary"]
	if !ok || inlineProj.Delivery != choreo.DeliveryInline {
		t.Fatalf("OrderSummary = %+v, want KindProjection inline", inlineProj)
	}
	asyncProj, ok := byKindName["projection:AsyncAnalytics"]
	if !ok || asyncProj.Delivery != choreo.DeliveryAsync {
		t.Fatalf("AsyncAnalytics = %+v, want KindProjection async", asyncProj)
	}
	relayReactor, ok := byKindName["reactor:OrderRelay"]
	if !ok || relayReactor.Kind != choreo.KindReactor {
		t.Fatalf("OrderRelay = %+v, want KindReactor", relayReactor)
	}
	notifierReactor, ok := byKindName["reactor:OrderNotifier"]
	if !ok || notifierReactor.Kind != choreo.KindReactor {
		t.Fatalf("OrderNotifier = %+v, want KindReactor", notifierReactor)
	}

	report, err := spec.Verify(ws, snap, spec.VerifyConfig{})
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if !report.OK {
		t.Fatalf("expected clean verification, got mismatches: %+v", report.Mismatches)
	}

	// Drift in projection delivery is caught by Verify.
	drifted := *snap
	drifted.Nodes = slices.Clone(snap.Nodes)
	for i := range drifted.Nodes {
		if drifted.Nodes[i].Kind == choreo.KindProjection && drifted.Nodes[i].Name == "OrderSummary" {
			drifted.Nodes[i].Delivery = choreo.DeliveryAsync
		}
	}
	driftReport, err := spec.Verify(ws, &drifted, spec.VerifyConfig{})
	if err != nil {
		t.Fatalf("Verify drifted: %v", err)
	}
	if driftReport.OK {
		t.Fatal("expected delivery-mismatch on drifted snapshot")
	}
	var sawDelivery bool
	for _, m := range driftReport.Mismatches {
		if m.Kind == "delivery-mismatch" {
			sawDelivery = true
		}
	}
	if !sawDelivery {
		t.Fatalf("mismatches = %+v, want delivery-mismatch", driftReport.Mismatches)
	}
}
