package public

import "errors"

// ErrOrderNotFound indicates no projected order summary exists for the requested order ID.
var ErrOrderNotFound = errors.New("ordering: order not found")
