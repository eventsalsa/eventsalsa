//go:build integration

package integration_test

import (
	"net/http"
	"testing"
	"uuid"

	apphttp "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/delivery/http"
	orderingdomain "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/ordering/domain"
)

func TestFulfillPaidOrder(t *testing.T) {
	orderID := newOrderID()
	api := newOrderClient(t, "happy-order", apphttp.RoleCustomer)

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

func TestAgentAssistedPlaceOrder(t *testing.T) {
	orderID := newOrderID()
	cust := newOrderClient(t, "agent-assisted-order", apphttp.RoleCustomer)
	agent := cust.asRole(apphttp.RoleSupportAgent)

	cust.CreateOrder(orderID, "cust-42")
	cust.AddOrderItem(orderID, "SKU-VIP", 7500, 1)
	agent.PlaceOrder(orderID)

	summary := agent.AwaitOrderStatus(orderID, orderingdomain.StatusFulfillmentRequested)
	if summary.GetOrderId() != orderID {
		t.Fatalf("OrderId = %q, want %q", summary.GetOrderId(), orderID)
	}
	if summary.GetDisplayTotal() != "$75.00" {
		t.Fatalf("DisplayTotal = %q, want $75.00", summary.GetDisplayTotal())
	}
	if summary.GetVersion() != 5 {
		t.Fatalf("Version = %d, want 5", summary.GetVersion())
	}
}

func TestCancelOrderWhenPaymentDeclined(t *testing.T) {
	orderID := newOrderID()
	api := newOrderClient(t, "declined-payment", apphttp.RoleCustomer)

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
	api := newOrderClient(t, "empty-order-rejected", apphttp.RoleCustomer)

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

func TestEdgeRejectsUnauthenticatedAndUnauthorizedCallers(t *testing.T) {
	anon := newOrderClient(t, "", "")
	anon.CreateOrderExpectStatus(newOrderID(), "cust-anon", http.StatusUnauthorized)
	anon.withToken("tampered.signature").CreateOrderExpectStatus(newOrderID(), "cust-bad", http.StatusUnauthorized)

	agent := newOrderClient(t, "", apphttp.RoleSupportAgent)
	agent.CreateOrderExpectStatus(newOrderID(), "cust-42", http.StatusForbidden)

	viewer := newOrderClient(t, "", apphttp.RoleReadOnlyViewer)
	viewer.PlaceOrderExpectStatus(newOrderID(), http.StatusForbidden)
}

func TestGetUnknownOrderReturnsNotFound(t *testing.T) {
	api := newOrderClient(t, "", apphttp.RoleReadOnlyViewer)
	api.GetOrderExpectStatus("ord-missing-"+uuid.New().String()[:8], http.StatusNotFound)
}

func newOrderID() string {
	return "ord-" + uuid.New().String()[:8]
}
