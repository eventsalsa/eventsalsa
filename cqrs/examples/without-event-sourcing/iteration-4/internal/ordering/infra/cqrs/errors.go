package cqrs

import "errors"

var (
	// ErrEmptyCommand indicates a nil Protobuf command was dispatched.
	ErrEmptyCommand = errors.New("ordering cqrs: command cannot be nil")
	// ErrEmptyQuery indicates a nil Protobuf query was executed.
	ErrEmptyQuery = errors.New("ordering cqrs: query cannot be nil")
	// ErrMissingDB indicates GetOrderSummaryHandler was created without a pgxpool.Pool.
	ErrMissingDB = errors.New("ordering cqrs: database pool cannot be nil")
)
