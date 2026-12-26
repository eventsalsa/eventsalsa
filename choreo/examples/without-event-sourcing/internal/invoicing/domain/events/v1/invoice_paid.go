package v1

// InvoicePaid records successful payment settlement for an invoice.
type InvoicePaid struct {
	InvoiceID   string `json:"invoice_id"`
	AmountCents int64  `json:"amount_cents"`
}
