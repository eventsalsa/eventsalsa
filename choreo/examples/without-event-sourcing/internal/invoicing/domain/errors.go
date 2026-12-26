package domain

import "errors"

var (
	// ErrAlreadyIssued indicates an invoice ID already exists.
	ErrAlreadyIssued = errors.New("invoicing: invoice already issued")
	// ErrNotFound indicates the target invoice does not exist.
	ErrNotFound = errors.New("invoicing: invoice not found")
	// ErrEmptyCustomerID indicates customer_id is blank.
	ErrEmptyCustomerID = errors.New("invoicing: customer id is required")
	// ErrEmptyCustomerEmail indicates customer_email is blank.
	ErrEmptyCustomerEmail = errors.New("invoicing: customer email is required")
	// ErrEmptyTaxID indicates tax_id is blank.
	ErrEmptyTaxID = errors.New("invoicing: tax id is required")
	// ErrInvalidAmount indicates total_cents or amount_cents is not positive.
	ErrInvalidAmount = errors.New("invoicing: amount must be positive")
	// ErrNotDraft indicates SendInvoice was attempted outside DRAFT status.
	ErrNotDraft = errors.New("invoicing: invoice must be in DRAFT status to send")
	// ErrNotSent indicates RecordSettlement was attempted before the invoice was sent.
	ErrNotSent = errors.New("invoicing: invoice must be in SENT status to settle")
	// ErrAlreadySettled indicates RecordSettlement was attempted on a paid or failed invoice.
	ErrAlreadySettled = errors.New("invoicing: invoice is already settled")
	// ErrAlreadyPaid indicates VoidInvoice was attempted on a paid invoice.
	ErrAlreadyPaid = errors.New("invoicing: cannot void a paid invoice")
)
