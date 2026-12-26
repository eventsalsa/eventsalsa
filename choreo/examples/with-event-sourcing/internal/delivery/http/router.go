// Package http exposes HTTP delivery handlers for the ordering command and query buses.
package http

import (
	stdhttp "net/http"

	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/query"
)

// NewHandler constructs an HTTP router exposing authenticated ordering command and query endpoints.
func NewHandler(cmds *command.Bus, qs *query.Bus, auth *TokenAuthority) stdhttp.Handler {
	mux := stdhttp.NewServeMux()
	mux.HandleFunc(
		"POST /orders",
		authenticateAndAuthorize(auth, []string{RoleCustomer}, handleCreateOrder(cmds)),
	)
	mux.HandleFunc(
		"POST /orders/{id}/items",
		authenticateAndAuthorize(auth, []string{RoleCustomer}, handleAddOrderItem(cmds)),
	)
	mux.HandleFunc(
		"POST /orders/{id}/place",
		authenticateAndAuthorize(auth, []string{RoleCustomer, RoleSupportAgent}, handlePlaceOrder(cmds)),
	)
	mux.HandleFunc(
		"GET /orders/{id}",
		authenticateAndAuthorize(auth, []string{RoleCustomer, RoleSupportAgent, RoleReadOnlyViewer}, handleGetOrder(qs)),
	)
	return mux
}
