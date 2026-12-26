package v1

// InvoiceVoided records cancellation of an unpaid invoice.
type InvoiceVoided struct {
	InvoiceID string `json:"invoice_id"`
	Reason    string `json:"reason"`
}
