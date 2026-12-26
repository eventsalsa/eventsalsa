package v1

// InvoiceSent records that an invoice was dispatched for payment collection.
type InvoiceSent struct {
	InvoiceID  string `json:"invoice_id"`
	TotalCents int64  `json:"total_cents"`
}
