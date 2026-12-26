package http

import (
	"encoding/json"
	"net/http"

	"eventsalsa.dev/choreo/examples/without-event-sourcing/internal/invoicing/public/commands"
	"eventsalsa.dev/choreo/examples/without-event-sourcing/internal/invoicing/public/queries"
	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/query"
)

type issueInvoiceRequest struct {
	InvoiceID     string `json:"invoiceId"`
	CustomerID    string `json:"customerId"`
	CustomerEmail string `json:"customerEmail"`
	TaxID         string `json:"taxId"`
	TotalCents    int64  `json:"totalCents"`
}

type voidInvoiceRequest struct {
	Reason string `json:"reason"`
}

func handleIssueInvoice(cmds *command.Bus) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req issueInvoiceRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid payload")
			return
		}
		err := cmds.Dispatch(r.Context(), commands.IssueInvoice{
			InvoiceID:     req.InvoiceID,
			CustomerID:    req.CustomerID,
			CustomerEmail: req.CustomerEmail,
			TaxID:         req.TaxID,
			TotalCents:    req.TotalCents,
		})
		if err != nil {
			writeDomainError(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, map[string]string{"invoiceId": req.InvoiceID})
	}
}

func handleSendInvoice(cmds *command.Bus) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		invoiceID := r.PathValue("id")
		if err := cmds.Dispatch(r.Context(), commands.SendInvoice{InvoiceID: invoiceID}); err != nil {
			writeDomainError(w, err)
			return
		}
		writeJSON(w, http.StatusAccepted, map[string]string{"invoiceId": invoiceID})
	}
}

func handleVoidInvoice(cmds *command.Bus) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		invoiceID := r.PathValue("id")
		var req voidInvoiceRequest
		if r.ContentLength > 0 {
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				writeError(w, http.StatusBadRequest, "invalid payload")
				return
			}
		}
		if err := cmds.Dispatch(r.Context(), commands.VoidInvoice{
			InvoiceID: invoiceID,
			Reason:    req.Reason,
		}); err != nil {
			writeDomainError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"invoiceId": invoiceID})
	}
}

func handleGetInvoice(qs *query.Bus) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		invoiceID := r.PathValue("id")
		summary, err := query.Execute[*queries.InvoiceSummary](r.Context(), qs, queries.GetInvoiceSummaryV1{
			InvoiceID: invoiceID,
		})
		if err != nil {
			writeDomainError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, summary)
	}
}
