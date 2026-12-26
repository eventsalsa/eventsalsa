// Package v1 defines version 1 domain event payloads for the invoicing bounded context.
package v1

// InvoiceIssued records creation of a new draft invoice with encrypted PII fields.
type InvoiceIssued struct {
	InvoiceID     string `json:"invoice_id"`
	CustomerID    string `json:"customer_id"`
	CustomerEmail string `json:"customer_email"`
	TaxID         string `json:"tax_id"`
	TotalCents    int64  `json:"total_cents"`
}
