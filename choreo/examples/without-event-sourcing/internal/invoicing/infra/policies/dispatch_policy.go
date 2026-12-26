// Package policies implements side-effecting domain policy runners for the invoicing context.
package policies

import (
	"context"
	"errors"

	"eventsalsa.dev/choreo/examples/without-event-sourcing/internal/invoicing/domain"
	v1 "eventsalsa.dev/choreo/examples/without-event-sourcing/internal/invoicing/domain/events/v1"
	"eventsalsa.dev/choreo/examples/without-event-sourcing/internal/invoicing/infra/gateways"
)

// BillingPolicy handles InvoiceSent by always calling PaymentGateway and additionally calling
// EmailNotifier when total_cents meets or exceeds domain.HighValueThresholdCents.
type BillingPolicy struct {
	payments gateways.PaymentGateway
	notifier gateways.EmailNotifier
}

// NewBillingPolicy constructs BillingPolicy with injected outbound gateway ports.
func NewBillingPolicy(payments gateways.PaymentGateway, notifier gateways.EmailNotifier) (*BillingPolicy, error) {
	if payments == nil || notifier == nil {
		return nil, errors.New("billing policy: payment gateway and email notifier are required")
	}
	return &BillingPolicy{
		payments: payments,
		notifier: notifier,
	}, nil
}

// DispatchPaymentGateway runs the unguarded BillingPolicy rule calling PaymentGateway.
func (p *BillingPolicy) DispatchPaymentGateway(ctx context.Context, ev v1.InvoiceSent) error {
	return p.payments.RequestPayment(ctx, gateways.PaymentRequest{
		InvoiceID:  ev.InvoiceID,
		TotalCents: ev.TotalCents,
	})
}

// NotifyHighValue runs the guarded BillingPolicy rule calling EmailNotifier for high-value invoices.
func (p *BillingPolicy) NotifyHighValue(ctx context.Context, ev v1.InvoiceSent) error {
	if ev.TotalCents < domain.HighValueThresholdCents {
		return nil
	}
	return p.notifier.SendHighValueAlert(ctx, gateways.HighValueAlert{
		InvoiceID:  ev.InvoiceID,
		TotalCents: ev.TotalCents,
	})
}

// HandleInvoiceSent evaluates both unguarded and guarded BillingPolicy rules for ev.
func (p *BillingPolicy) HandleInvoiceSent(ctx context.Context, ev v1.InvoiceSent) error {
	if err := p.DispatchPaymentGateway(ctx, ev); err != nil {
		return err
	}
	return p.NotifyHighValue(ctx, ev)
}
