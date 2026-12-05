package domain

// Payment statuses stored in payments.payments.
const (
	StatusCaptured = "CAPTURED"
	StatusDeclined = "DECLINED"
)

// Payment holds the write-side decision state for an order's payment record.
type Payment struct {
	OrderID       string
	PaymentID     string
	Status        string
	DeclineReason string
	AmountCents   int64
}

// InitialPayment constructs the zero Payment decision state for orderID.
func InitialPayment(orderID string) Payment {
	return Payment{OrderID: orderID}
}

// EvolvePayment folds one payment domain event into Payment state without side effects.
func EvolvePayment(state Payment, ev any) Payment {
	switch e := ev.(type) {
	case PaymentCaptured:
		state.PaymentID = e.PaymentID
		state.OrderID = e.OrderID
		state.AmountCents = e.AmountCents
		state.Status = StatusCaptured
	case PaymentDeclined:
		state.PaymentID = e.PaymentID
		state.OrderID = e.OrderID
		state.Status = StatusDeclined
		state.DeclineReason = e.Reason
	}
	return state
}
