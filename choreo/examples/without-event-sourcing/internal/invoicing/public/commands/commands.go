// Package commands exports versioned public command contracts for the invoicing bounded context.
package commands

// IssueInvoice requests creation of a new draft invoice.
type IssueInvoice struct {
	InvoiceID     string
	CustomerID    string
	CustomerEmail string
	TaxID         string
	TotalCents    int64
}

// SendInvoice requests dispatching a draft invoice for payment collection.
type SendInvoice struct {
	InvoiceID string
}

// RecordSettlement records an authenticated settlement callback from the payment gateway.
type RecordSettlement struct {
	InvoiceID   string
	Status      string
	Reason      string
	AmountCents int64
}

// VoidInvoice requests voiding an unpaid invoice (idempotent when already voided).
type VoidInvoice struct {
	InvoiceID string
	Reason    string
}
