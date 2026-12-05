package domain

import "strings"

// CapturedPayment carries payment settlement facts in Ordering's ubiquitous language.
type CapturedPayment struct {
	PaymentID   string
	OrderID     string
	AmountCents int64
}

// DeclinedPayment carries payment refusal facts in Ordering's ubiquitous language.
type DeclinedPayment struct {
	PaymentID string
	OrderID   string
	Reason    string
}

// PaymentPolicy determines how Ordering reacts to payment settlement facts.
type PaymentPolicy struct{}

// DecideOnCapture confirms an order when captured funds cover its total,
// or cancels it if the captured amount falls short.
//
//nolint:gocritic // hugeParam: value copy keeps pure policy call sites ergonomic
func (PaymentPolicy) DecideOnCapture(order Order, payment CapturedPayment) (cmd any, ok bool) {
	if order.Status == "" {
		return nil, false
	}
	if payment.AmountCents < order.TotalCents {
		return CancelOrder{
			OrderID: order.ID,
			Reason:  "insufficient payment amount",
		}, true
	}
	return ConfirmOrder{OrderID: order.ID}, true
}

// DecideOnDecline cancels an order when its payment is declined.
func (PaymentPolicy) DecideOnDecline(payment DeclinedPayment) CancelOrder {
	reason := strings.TrimSpace(payment.Reason)
	if reason == "" {
		reason = "payment declined"
	}
	return CancelOrder{
		OrderID: payment.OrderID,
		Reason:  reason,
	}
}
