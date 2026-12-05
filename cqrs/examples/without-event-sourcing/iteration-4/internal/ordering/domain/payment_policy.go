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

// PaymentPolicy translates payment outcome facts into Ordering commands.
type PaymentPolicy struct{}

// DecideOnCapture plans ConfirmOrder carrying captured funds for aggregate verification.
func (PaymentPolicy) DecideOnCapture(payment CapturedPayment) (ConfirmOrder, bool) {
	if strings.TrimSpace(payment.OrderID) == "" {
		return ConfirmOrder{}, false
	}
	return ConfirmOrder{
		OrderID:         payment.OrderID,
		PaidAmountCents: payment.AmountCents,
	}, true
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
