// Package http exposes HTTP delivery handlers for the ordering command and query buses.
package http

import (
	stdhttp "net/http"

	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/query"
)

// NewHandler constructs an HTTP router exposing ordering command and query endpoints.
func NewHandler(cmds *command.Bus, qs *query.Bus) stdhttp.Handler {
	mux := stdhttp.NewServeMux()
	mux.HandleFunc("POST /orders", handleCreateOrder(cmds))
	mux.HandleFunc("POST /orders/{id}/items", handleAddOrderItem(cmds))
	mux.HandleFunc("POST /orders/{id}/place", handlePlaceOrder(cmds))
	mux.HandleFunc("GET /orders/{id}", handleGetOrder(qs))
	return mux
}
