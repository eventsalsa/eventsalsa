package domain

// Status values represent authoritative order lifecycle states.
const (
	StatusPlaced    = "PLACED"
	StatusConfirmed = "CONFIRMED"
	StatusCanceled  = "CANCELED"
)

// Order holds the write-side decision state folded from ordering events.
type Order struct {
	ID           string
	CustomerID   string
	Status       string
	CancelReason string
	TotalCents   int64
}

// InitialOrder constructs the zero decision state for a given order identity.
func InitialOrder(id string) Order {
	return Order{ID: id}
}

// EvolveOrder applies one domain event to Order state without side effects.
func EvolveOrder(state Order, ev any) Order {
	switch e := ev.(type) {
	case OrderPlaced:
		state.ID = e.OrderID
		state.CustomerID = e.CustomerID
		state.Status = StatusPlaced
		state.TotalCents = e.TotalCents
	case OrderConfirmed:
		state.Status = StatusConfirmed
	case OrderCanceled:
		state.Status = StatusCanceled
		state.CancelReason = e.Reason
	}
	return state
}
