package domain

import "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/payments/domain/events"

// Payment statuses folded from Payment events.
const (
	StatusCaptured = "CAPTURED"
	StatusDeclined = "DECLINED"
)

// Payment holds write-side decision state for one order's payment stream.
type Payment struct {
	OrderID       string
	PaymentID     string
	Status        string
	DeclineReason string
	AmountCents   int64
	Version       int64
}

// InitialPayment constructs zero Payment decision state keyed by orderID.
func InitialPayment(orderID string) Payment {
	return Payment{OrderID: orderID}
}

// EvolvePayment applies one domain event onto Payment state.
//
//nolint:gocritic // hugeParam: matches persistence.Decider value signature
func EvolvePayment(state Payment, ev any) Payment {
	switch e := ev.(type) {
	case events.PaymentCaptured:
		state.PaymentID = e.PaymentID
		state.Status = StatusCaptured
		state.AmountCents = e.AmountCents
		state.Version++
	case events.PaymentDeclined:
		state.PaymentID = e.PaymentID
		state.Status = StatusDeclined
		state.DeclineReason = e.Reason
		state.Version++
	}
	return state
}
