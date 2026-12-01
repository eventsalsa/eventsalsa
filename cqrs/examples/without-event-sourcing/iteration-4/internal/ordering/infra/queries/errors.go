package queries

import "errors"

var (
	// ErrEmptyQuery indicates a nil Protobuf query reached the read handler.
	ErrEmptyQuery = errors.New("ordering queries: query cannot be nil")
	// ErrSummaryNotFound indicates the async read model has not projected the order yet.
	ErrSummaryNotFound = errors.New("ordering queries: order summary not found")
)
