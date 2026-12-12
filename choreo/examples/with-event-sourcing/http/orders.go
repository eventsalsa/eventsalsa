package http

import (
	stdhttp "net/http"

	orderingcommands "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/ordering/public/commands"
	orderingqueries "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/ordering/public/queries"
	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/query"
)

type createOrderRequest struct {
	OrderID    string `json:"orderId"`
	CustomerID string `json:"customerId"`
}

type addItemRequest struct {
	SKU       string `json:"sku"`
	UnitCents int64  `json:"unitCents"`
	Quantity  int64  `json:"quantity"`
}

func handleCreateOrder(cmds *command.Bus) stdhttp.HandlerFunc {
	return func(w stdhttp.ResponseWriter, r *stdhttp.Request) {
		var req createOrderRequest
		if !decodeJSON(w, r, &req) {
			return
		}
		err := cmds.Dispatch(r.Context(), &orderingcommands.CreateOrder{
			OrderId:    req.OrderID,
			CustomerId: req.CustomerID,
		})
		writeCommandResponse(w, err, stdhttp.StatusCreated)
	}
}

func handleAddOrderItem(cmds *command.Bus) stdhttp.HandlerFunc {
	return func(w stdhttp.ResponseWriter, r *stdhttp.Request) {
		var req addItemRequest
		if !decodeJSON(w, r, &req) {
			return
		}
		err := cmds.Dispatch(r.Context(), &orderingcommands.AddOrderItem{
			OrderId:   r.PathValue("id"),
			Sku:       req.SKU,
			UnitCents: req.UnitCents,
			Quantity:  req.Quantity,
		})
		writeCommandResponse(w, err, stdhttp.StatusOK)
	}
}

func handlePlaceOrder(cmds *command.Bus) stdhttp.HandlerFunc {
	return func(w stdhttp.ResponseWriter, r *stdhttp.Request) {
		err := cmds.Dispatch(r.Context(), &orderingcommands.PlaceOrder{
			OrderId: r.PathValue("id"),
		})
		writeCommandResponse(w, err, stdhttp.StatusAccepted)
	}
}

func handleGetOrder(qs *query.Bus) stdhttp.HandlerFunc {
	return func(w stdhttp.ResponseWriter, r *stdhttp.Request) {
		summary, err := query.Execute[*orderingqueries.OrderSummary](
			r.Context(),
			qs,
			&orderingqueries.GetOrderSummary{OrderId: r.PathValue("id")},
		)
		if err != nil {
			writeQueryError(w, err)
			return
		}
		writeJSON(w, stdhttp.StatusOK, summary)
	}
}
