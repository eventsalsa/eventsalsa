package v1

// InvoiceFailed records a failed payment settlement attempt reported by the gateway.
type InvoiceFailed struct {
	InvoiceID string `json:"invoice_id"`
	Reason    string `json:"reason"`
}
