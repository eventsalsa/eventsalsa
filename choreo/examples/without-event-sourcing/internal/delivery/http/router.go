package http

import (
	"net/http"

	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/query"
)

// NewHandler mounts invoicing HTTP endpoints and authenticated PaymentGateway webhook ingress.
func NewHandler(
	cmds *command.Bus,
	qs *query.Bus,
	auth *TokenAuthority,
	webhookVerifier *WebhookVerifier,
) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /invoices", auth.requireRole(RoleAccountant, handleIssueInvoice(cmds)))
	mux.HandleFunc("POST /invoices/{id}/send", auth.requireRole(RoleAccountant, handleSendInvoice(cmds)))
	mux.HandleFunc("POST /invoices/{id}/void", auth.requireRole(RoleAccountant, handleVoidInvoice(cmds)))
	mux.HandleFunc("GET /invoices/{id}", auth.requireRole("", handleGetInvoice(qs)))
	mux.HandleFunc("POST /webhooks/payment-gateway", handleSettlementWebhook(cmds, webhookVerifier))
	return mux
}
