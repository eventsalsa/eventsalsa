//go:build integration

package integration_test

import (
	"net/http"
	"testing"
	"uuid"

	orderingdomain "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/ordering/domain"
)

func TestFulfillPaidOrder(t *testing.T) {
	orderID := newOrderID()
	api := newOrderClient(t, "happy-order")

	api.CreateOrder(orderID, "cust-42")
	api.AddOrderItem(orderID, "SKU-BOOT", 5000, 2)
	api.PlaceOrder(orderID)

	summary := api.AwaitOrderStatus(orderID, orderingdomain.StatusFulfillmentRequested)
	if summary.GetOrderId() != orderID {
		t.Fatalf("OrderId = %q, want %q", summary.GetOrderId(), orderID)
	}
	if summary.GetCustomerName() != "Ada Lovelace" {
		t.Fatalf("CustomerName = %q, want Ada Lovelace", summary.GetCustomerName())
	}
	if summary.GetItemCount() != 2 {
		t.Fatalf("ItemCount = %d, want 2", summary.GetItemCount())
	}
	if summary.GetDisplayTotal() != "$100.00" {
		t.Fatalf("DisplayTotal = %q, want $100.00", summary.GetDisplayTotal())
	}
	if summary.GetFulfillmentCarrier() != orderingdomain.DefaultCarrier {
		t.Fatalf("FulfillmentCarrier = %q, want %q", summary.GetFulfillmentCarrier(), orderingdomain.DefaultCarrier)
	}
	if summary.GetCancelReason() != "" {
		t.Fatalf("CancelReason = %q, want empty", summary.GetCancelReason())
	}
	if summary.GetVersion() != 5 {
		t.Fatalf("Version = %d, want 5", summary.GetVersion())
	}
}

func TestCancelOrderWhenPaymentDeclined(t *testing.T) {
	orderID := newOrderID()
	api := newOrderClient(t, "declined-payment")

	api.CreateOrder(orderID, "cust-declined")
	api.AddOrderItem(orderID, "SKU-BOOT", 5000, 2)
	api.PlaceOrder(orderID)

	summary := api.AwaitOrderStatus(orderID, orderingdomain.StatusCanceled)
	if summary.GetCustomerName() != "Grace Hopper" {
		t.Fatalf("CustomerName = %q, want Grace Hopper", summary.GetCustomerName())
	}
	if summary.GetItemCount() != 2 {
		t.Fatalf("ItemCount = %d, want 2", summary.GetItemCount())
	}
	if summary.GetDisplayTotal() != "$100.00" {
		t.Fatalf("DisplayTotal = %q, want $100.00", summary.GetDisplayTotal())
	}
	if summary.GetCancelReason() != "card declined" {
		t.Fatalf("CancelReason = %q, want %q", summary.GetCancelReason(), "card declined")
	}
	if summary.GetFulfillmentCarrier() != "" {
		t.Fatalf("FulfillmentCarrier = %q, want empty", summary.GetFulfillmentCarrier())
	}
	if summary.GetVersion() != 4 {
		t.Fatalf("Version = %d, want 4", summary.GetVersion())
	}
}

func TestRejectPlacingEmptyOrder(t *testing.T) {
	orderID := newOrderID()
	api := newOrderClient(t, "empty-order-rejected")

	api.CreateOrder(orderID, "cust-7")
	api.PlaceOrderExpectStatus(orderID, http.StatusUnprocessableEntity)

	summary := api.GetOrder(orderID)
	if summary.GetStatus() != orderingdomain.StatusDraft {
		t.Fatalf("Status = %q, want %q", summary.GetStatus(), orderingdomain.StatusDraft)
	}
	if summary.GetCustomerName() != "cust-7" {
		t.Fatalf("CustomerName = %q, want cust-7", summary.GetCustomerName())
	}
	if summary.GetItemCount() != 0 {
		t.Fatalf("ItemCount = %d, want 0", summary.GetItemCount())
	}
	if summary.GetDisplayTotal() != "$0.00" {
		t.Fatalf("DisplayTotal = %q, want $0.00", summary.GetDisplayTotal())
	}
	if summary.GetVersion() != 1 {
		t.Fatalf("Version = %d, want 1", summary.GetVersion())
	}
}

func TestGetUnknownOrderReturnsNotFound(t *testing.T) {
	api := newOrderClient(t, "")
	api.GetOrderExpectStatus("ord-missing-"+uuid.New().String()[:8], http.StatusNotFound)
}

func newOrderID() string {
	return "ord-" + uuid.New().String()[:8]
}
