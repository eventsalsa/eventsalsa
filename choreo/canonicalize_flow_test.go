package choreo_test

import (
	"testing"

	"eventsalsa.dev/choreo"
)

func TestCanonicalize_FlowSummaryScopesPreDomainRejectionToAnchorRoot(t *testing.T) {
	t.Parallel()

	t.Run("unrelated_sibling_root_rejection_does_not_taint_anchor_outcome", func(t *testing.T) {
		t.Parallel()
		snap, err := choreo.Canonicalize([]choreo.RawNode{
			{
				ID:        "c1",
				TraceID:   "t1",
				FlowKey:   "place-order",
				Actor:     "Customer",
				BC:        "ordering",
				Kind:      choreo.KindCommand,
				Name:      "PlaceOrder",
				Outcome:   choreo.OutcomeSucceeded,
				Timestamp: "2026-01-01T00:00:01Z",
			},
			{
				ID:        "e1",
				ParentID:  "c1",
				TraceID:   "t1",
				FlowKey:   "place-order",
				BC:        "ordering",
				Kind:      choreo.KindEvent,
				Name:      "OrderPlaced",
				Outcome:   choreo.OutcomeSucceeded,
				Timestamp: "2026-01-01T00:00:02Z",
			},
			{
				ID:        "ext2",
				TraceID:   "t1",
				FlowKey:   "place-order",
				Kind:      choreo.KindExternal,
				Name:      "Stripe",
				Outcome:   choreo.OutcomeRejected,
				Error:     "unrelated webhook signature error",
				Timestamp: "2026-01-01T00:00:03Z",
			},
		})
		if err != nil {
			t.Fatalf("Canonicalize: %v", err)
		}
		if len(snap.Flows) != 1 {
			t.Fatalf("len(snap.Flows) = %d, want 1", len(snap.Flows))
		}
		fl := snap.Flows[0]
		if fl.Name != "PlaceOrder" {
			t.Fatalf("Flow.Name = %q, want PlaceOrder", fl.Name)
		}
		if fl.Outcome != choreo.OutcomeSucceeded || fl.Error != "" {
			t.Fatalf("Flow outcome/error = (%q, %q), want (succeeded, \"\")", fl.Outcome, fl.Error)
		}
	})

	t.Run("anchor_root_pre_domain_rejection_propagates_to_flow", func(t *testing.T) {
		t.Parallel()
		snap, err := choreo.Canonicalize([]choreo.RawNode{
			{
				ID:        "ext1",
				TraceID:   "t1",
				FlowKey:   "webhook",
				Kind:      choreo.KindExternal,
				Name:      "Stripe",
				Outcome:   choreo.OutcomeRejected,
				Error:     "bad signature",
				Timestamp: "2026-01-01T00:00:01Z",
			},
			{
				ID:           "in1",
				ParentID:     "ext1",
				TraceID:      "t1",
				FlowKey:      "webhook",
				BC:           "payments",
				Kind:         choreo.KindBoundary,
				BoundaryRole: choreo.BoundaryInboundACL,
				Name:         "Stripe Webhook ACL",
				External:     "Stripe",
				Outcome:      choreo.OutcomeSucceeded,
				Timestamp:    "2026-01-01T00:00:02Z",
			},
			{
				ID:        "c1",
				ParentID:  "in1",
				TraceID:   "t1",
				FlowKey:   "webhook",
				BC:        "payments",
				Kind:      choreo.KindCommand,
				Name:      "HandleWebhook",
				External:  "Stripe",
				Outcome:   choreo.OutcomeSucceeded,
				Timestamp: "2026-01-01T00:00:03Z",
			},
		})
		if err != nil {
			t.Fatalf("Canonicalize: %v", err)
		}
		if len(snap.Flows) != 1 {
			t.Fatalf("len(snap.Flows) = %d, want 1", len(snap.Flows))
		}
		fl := snap.Flows[0]
		if fl.Name != "HandleWebhook" {
			t.Fatalf("Flow.Name = %q, want HandleWebhook", fl.Name)
		}
		if fl.Outcome != choreo.OutcomeRejected || fl.Error != "bad signature" {
			t.Fatalf("Flow outcome/error = (%q, %q), want (rejected, \"bad signature\")", fl.Outcome, fl.Error)
		}
	})

	t.Run("downstream_rejection_keeps_flow_outcome_succeeded", func(t *testing.T) {
		t.Parallel()
		snap, err := choreo.Canonicalize([]choreo.RawNode{
			{
				ID:        "c1",
				TraceID:   "t1",
				FlowKey:   "place-order",
				Actor:     "Customer",
				BC:        "ordering",
				Kind:      choreo.KindCommand,
				Name:      "PlaceOrder",
				Outcome:   choreo.OutcomeSucceeded,
				Timestamp: "2026-01-01T00:00:01Z",
			},
			{
				ID:        "e1",
				ParentID:  "c1",
				TraceID:   "t1",
				FlowKey:   "place-order",
				BC:        "ordering",
				Kind:      choreo.KindEvent,
				Name:      "OrderPlaced",
				Outcome:   choreo.OutcomeSucceeded,
				Timestamp: "2026-01-01T00:00:02Z",
			},
			{
				ID:        "p1",
				ParentID:  "e1",
				TraceID:   "t1",
				FlowKey:   "place-order",
				BC:        "ordering",
				Kind:      choreo.KindPolicy,
				Name:      "NotifyPolicy",
				Outcome:   choreo.OutcomeRejected,
				Error:     "smtp timeout",
				Timestamp: "2026-01-01T00:00:03Z",
			},
		})
		if err != nil {
			t.Fatalf("Canonicalize: %v", err)
		}
		if len(snap.Flows) != 1 {
			t.Fatalf("len(snap.Flows) = %d, want 1", len(snap.Flows))
		}
		fl := snap.Flows[0]
		if fl.Outcome != choreo.OutcomeSucceeded || fl.Error != "" {
			t.Fatalf("Flow outcome/error = (%q, %q), want (succeeded, \"\")", fl.Outcome, fl.Error)
		}
	})
}
