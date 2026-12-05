package bootstrap

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5"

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

// NewHTTPHandler constructs the HTTP router exposing ordering command and query endpoints.
func NewHTTPHandler(cmds *command.Bus, qs *query.Bus) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /orders", handleCreateOrder(cmds))
	mux.HandleFunc("POST /orders/{id}/items", handleAddOrderItem(cmds))
	mux.HandleFunc("POST /orders/{id}/place", handlePlaceOrder(cmds))
	mux.HandleFunc("GET /orders/{id}", handleGetOrder(qs))
	return mux
}

func handleCreateOrder(cmds *command.Bus) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req createOrderRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		err := cmds.Dispatch(r.Context(), &orderingcommands.CreateOrder{
			OrderId:    req.OrderID,
			CustomerId: req.CustomerID,
		})
		writeCommandResponse(w, err, http.StatusCreated)
	}
}

func handleAddOrderItem(cmds *command.Bus) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req addItemRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		err := cmds.Dispatch(r.Context(), &orderingcommands.AddOrderItem{
			OrderId:   r.PathValue("id"),
			Sku:       req.SKU,
			UnitCents: req.UnitCents,
			Quantity:  req.Quantity,
		})
		writeCommandResponse(w, err, http.StatusOK)
	}
}

func handlePlaceOrder(cmds *command.Bus) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		err := cmds.Dispatch(r.Context(), &orderingcommands.PlaceOrder{
			OrderId: r.PathValue("id"),
		})
		writeCommandResponse(w, err, http.StatusAccepted)
	}
}

func handleGetOrder(qs *query.Bus) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		summary, err := query.Execute[*orderingqueries.OrderSummary](
			r.Context(),
			qs,
			&orderingqueries.GetOrderSummary{OrderId: r.PathValue("id")},
		)
		if err != nil {
			status := http.StatusInternalServerError
			if errors.Is(err, pgx.ErrNoRows) {
				status = http.StatusNotFound
			}
			http.Error(w, err.Error(), status)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if encErr := json.NewEncoder(w).Encode(summary); encErr != nil {
			http.Error(w, encErr.Error(), http.StatusInternalServerError)
		}
	}
}

func writeCommandResponse(w http.ResponseWriter, err error, okStatus int) {
	if err == nil {
		w.WriteHeader(okStatus)
		return
	}
	if command.IsRejected(err) {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	http.Error(w, err.Error(), http.StatusInternalServerError)
}
