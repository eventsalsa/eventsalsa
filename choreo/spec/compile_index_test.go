package spec

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"eventsalsa.dev/choreo"
)

func parseWorkspaceForIndexTest(t *testing.T, name, src string) *Workspace {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o600); err != nil {
		t.Fatalf("write spec %s: %v", name, err)
	}
	ws, diags, err := LoadPath(dir)
	if err != nil {
		t.Fatalf("LoadPath(%s): %v", name, err)
	}
	if len(diags) > 0 {
		t.Fatalf("unexpected parse diagnostics for %s: %+v", name, diags)
	}
	return ws
}

func TestBuildIndex_RejectsDuplicateAndConflictingDeclarations(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		src     string
		wantErr string
	}{
		{
			name: "duplicate aggregate",
			src: `
context orders {
  aggregate Order
  aggregate Order
}
`,
			wantErr: `duplicate aggregate "Order" in context "orders"`,
		},
		{
			name: "duplicate command",
			src: `
context orders {
  event OrderPlaced v1
  command PlaceOrder { emits OrderPlaced }
  command PlaceOrder { emits OrderPlaced }
}
`,
			wantErr: `duplicate command "PlaceOrder" in context "orders"`,
		},
		{
			name: "duplicate projection",
			src: `
context orders {
  event OrderPlaced v1
  projection OrderView { on OrderPlaced }
  projection OrderView { on OrderPlaced }
}
`,
			wantErr: `duplicate projection "OrderView" in context "orders"`,
		},
		{
			name: "duplicate policy",
			src: `
context orders {
  event OrderPlaced v1
  policy Notify { on OrderPlaced {} }
  policy Notify { on OrderPlaced {} }
}
`,
			wantErr: `duplicate policy "Notify" in context "orders"`,
		},
		{
			name: "duplicate event name and version",
			src: `
context orders {
  event OrderPlaced v1
  event OrderPlaced v1
}
`,
			wantErr: `duplicate event "OrderPlaced" v1 in context "orders"`,
		},
		{
			name: "duplicate contract across contexts",
			src: `
context billing {
  contract shared.order_placed.v1
}
context orders {
  contract shared.order_placed.v1
}
`,
			wantErr: `duplicate contract "shared.order_placed.v1"`,
		},
		{
			name: "duplicate scenario flow key",
			src: `
context orders {
  event OrderPlaced v1
  command PlaceOrder { emits OrderPlaced }
  actor Customer { dispatches PlaceOrder }
}
scenario "place-order" {
  flow orders.PlaceOrder by Customer -> succeeded
}
scenario "place-order" {
  flow orders.PlaceOrder by Customer -> succeeded
}
`,
			wantErr: `duplicate scenario "place-order"`,
		},
		{
			name: "duplicate actor command dispatch in single block",
			src: `
context orders {
  event OrderPlaced v1
  command PlaceOrder { emits OrderPlaced }
  actor Customer { dispatches PlaceOrder, PlaceOrder }
}
`,
			wantErr: `duplicate dispatch "PlaceOrder" for actor "Customer" in context "orders"`,
		},
		{
			name: "duplicate actor command dispatch across split blocks",
			src: `
context orders {
  event OrderPlaced v1
  command PlaceOrder { emits OrderPlaced }
  actor Customer { dispatches PlaceOrder }
  actor Customer { dispatches PlaceOrder }
}
`,
			wantErr: `duplicate dispatch "PlaceOrder" for actor "Customer" in context "orders"`,
		},
		{
			name: "duplicate external command dispatch with identical viaACL",
			src: `
context payments {
  event PaymentReceived v1
  command RecordPayment { emits PaymentReceived }
  external Stripe {
    dispatches RecordPayment via "Stripe ACL"
    dispatches RecordPayment via "Stripe ACL"
  }
}
`,
			wantErr: `duplicate dispatch "RecordPayment" for external system "Stripe" in context "payments"`,
		},
		{
			name: "conflicting external command dispatch with different viaACL",
			src: `
context payments {
  event PaymentReceived v1
  command RecordPayment { emits PaymentReceived }
  external Stripe {
    dispatches RecordPayment via "Stripe ACL"
  }
  external Stripe {
    dispatches RecordPayment via "Webhook ACL"
  }
}
`,
			wantErr: `conflicting dispatch "RecordPayment" for external system "Stripe" in context "payments"`,
		},
	}

	emptySnap := &choreo.Snapshot{Version: choreo.SnapshotVersion}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ws := parseWorkspaceForIndexTest(t, "dup.choreo", tc.src)

			if _, err := CompileSnapshot(ws); err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("CompileSnapshot err = %v, want substring %q", err, tc.wantErr)
			}
			if _, err := CompilePreviewSnapshot(ws); err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("CompilePreviewSnapshot err = %v, want substring %q", err, tc.wantErr)
			}
			if _, err := Verify(ws, emptySnap, VerifyConfig{AllowUnexercised: true}); err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("Verify err = %v, want substring %q", err, tc.wantErr)
			}
		})
	}
}

func TestBuildIndex_AllowsDistinctEventVersionsAndSplitDistinctDispatches(t *testing.T) {
	t.Parallel()

	src := `
context orders {
  event OrderPlaced v1
  event OrderPlaced v2
  event OrderCancelled v1
  event WebhookRecorded v1
  event RefundRecorded v1

  command PlaceOrder { emits OrderPlaced }
  command CancelOrder { emits OrderCancelled }
  command RecordWebhook { emits WebhookRecorded }
  command RecordRefund { emits RefundRecorded }

  actor Customer { dispatches PlaceOrder }
  actor Customer { dispatches CancelOrder }

  external Stripe { dispatches RecordWebhook via "Webhook ACL" }
  external Stripe { dispatches RecordRefund via "Refund ACL" }
}

scenario "multi-version-and-split-blocks" {
  flow orders.PlaceOrder by Customer -> succeeded {
    reaches orders.OrderPlaced
  }
  flow orders.CancelOrder by Customer -> succeeded {
    reaches orders.OrderCancelled
  }
  flow orders.RecordWebhook from Stripe -> succeeded {
    reaches orders.WebhookRecorded
  }
  flow orders.RecordRefund from Stripe -> succeeded {
    reaches orders.RefundRecorded
  }
}
`
	ws := parseWorkspaceForIndexTest(t, "valid_split.choreo", src)

	snap, err := CompileSnapshot(ws)
	if err != nil {
		t.Fatalf("CompileSnapshot: %v", err)
	}
	if _, err := CompilePreviewSnapshot(ws); err != nil {
		t.Fatalf("CompilePreviewSnapshot: %v", err)
	}
	rep, err := Verify(ws, snap, VerifyConfig{})
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if !rep.OK {
		t.Fatalf("expected Verify OK, got mismatches: %+v", rep.Mismatches)
	}
}
