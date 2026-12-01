package domain

import "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/payments/domain/events"

// Payment holds the event-sourced decision state for one order's payment stream.
type Payment struct {
	OrderID     string
	PaymentID   string
	AmountCents int64
	Version     int64
	Captured    bool
}

// InitialPayment constructs the zero decision state for orderID.
func InitialPayment(orderID string) Payment {
	return Payment{OrderID: orderID}
}

// EvolvePayment applies one domain event to Payment state.
func EvolvePayment(state Payment, ev any) Payment {
	if e, ok := ev.(events.PaymentCaptured); ok {
		state.PaymentID = e.PaymentID
		state.OrderID = e.OrderID
		state.AmountCents = e.AmountCents
		state.Captured = true
		state.Version++
	}
	return state
}
