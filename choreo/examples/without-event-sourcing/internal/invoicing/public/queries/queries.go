// Package queries exports versioned public query contracts and read models for the invoicing context.
package queries

// GetInvoiceSummaryV1 requests the current read model for a single invoice.
type GetInvoiceSummaryV1 struct {
	InvoiceID string
}

// InvoiceSummary represents the inline invoicing.invoice_summaries projection.
type InvoiceSummary struct {
	InvoiceID     string `json:"invoiceId"`
	CustomerID    string `json:"customerId"`
	Status        string `json:"status"`
	DisplayTotal  string `json:"displayTotal"`
	FailureReason string `json:"failureReason,omitempty"`
	VoidReason    string `json:"voidReason,omitempty"`
	TotalCents    int64  `json:"totalCents"`
	PaidCents     int64  `json:"paidCents"`
	Version       int64  `json:"version"`
}
