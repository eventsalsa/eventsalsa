package domain

// Payment lifecycle states.
const (
	StatusCaptured = "CAPTURED"
	StatusFailed   = "FAILED"
)

// Payment holds the write-side decision state for one order's payment attempt.
type Payment struct {
	OrderID       string
	PaymentID     string
	Status        string
	FailureReason string
	AmountCents   int64
}

// InitialPayment constructs the zero Payment decision state for orderID.
func InitialPayment(orderID string) Payment {
	return Payment{OrderID: orderID}
}

// EvolvePayment folds one payment domain event into Payment state.
func EvolvePayment(state Payment, ev any) Payment {
	switch e := ev.(type) {
	case PaymentCaptured:
		state.PaymentID = e.PaymentID
		state.OrderID = e.OrderID
		state.AmountCents = e.AmountCents
		state.Status = StatusCaptured
	case PaymentFailed:
		state.PaymentID = e.PaymentID
		state.OrderID = e.OrderID
		state.Status = StatusFailed
		state.FailureReason = e.Reason
	}
	return state
}
