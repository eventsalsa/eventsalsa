package spec_test

import (
	"testing"

	"eventsalsa.dev/choreo/spec"
)

func TestAggregateOwnership(t *testing.T) {
	t.Parallel()

	t.Run("nil workspace returns nil maps", func(t *testing.T) {
		cmds, evts := spec.AggregateOwnership(nil)
		if cmds != nil || evts != nil {
			t.Fatalf("expected nil maps, got cmds=%v evts=%v", cmds, evts)
		}
	})

	t.Run("extracts commands and events across contexts and omits blanks", func(t *testing.T) {
		ws := &spec.Workspace{
			Contexts: map[string]*spec.MergedContext{
				"ordering": {
					Commands: []*spec.CommandDecl{
						{Name: "PlaceOrder", Aggregate: spec.IdentRef{Name: "Order"}},
						{Name: "NoAggCmd"},
					},
					Events: []*spec.EventDecl{
						{Name: "OrderPlaced", Aggregate: spec.IdentRef{Name: "Order"}},
						{Name: "NoAggEvent"},
					},
				},
				"billing": {
					Commands: []*spec.CommandDecl{
						{Name: "CapturePayment", Aggregate: spec.IdentRef{Name: "Payment"}},
					},
					Events: []*spec.EventDecl{
						{Name: "PaymentCaptured", Aggregate: spec.IdentRef{Name: "Payment"}},
					},
				},
			},
		}
		cmds, evts := spec.AggregateOwnership(ws)
		if len(cmds) != 2 || cmds["ordering|PlaceOrder"] != "Order" || cmds["billing|CapturePayment"] != "Payment" {
			t.Fatalf("unexpected commands map: %v", cmds)
		}
		if len(evts) != 2 || evts["ordering|OrderPlaced"] != "Order" || evts["billing|PaymentCaptured"] != "Payment" {
			t.Fatalf("unexpected events map: %v", evts)
		}
	})
}
