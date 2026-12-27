package dlq

import "errors"

var (
	// ErrNotFound indicates that no matching active or archived entry exists.
	ErrNotFound = errors.New("dlq: entry not found")

	// ErrAlreadyClaimed indicates that an entry is currently leased by another
	// worker or its lease was superseded before finalization.
	ErrAlreadyClaimed = errors.New("dlq: entry is already claimed")

	// ErrInvalidEntry indicates that a NewEntry failed validation.
	ErrInvalidEntry = errors.New("dlq: invalid entry")

	// ErrInvalidFilter indicates that a query filter or subject filter failed validation.
	ErrInvalidFilter = errors.New("dlq: invalid filter")

	// ErrInvalidOutcome indicates that an archive outcome value is invalid.
	ErrInvalidOutcome = errors.New("dlq: invalid outcome")

	// ErrInvalidOption indicates that a configuration or operation option is invalid.
	ErrInvalidOption = errors.New("dlq: invalid option")

	// ErrNilObserver indicates that a nil observer (including a typed-nil) was supplied.
	ErrNilObserver = errors.New("dlq: observer is nil")

	// ErrEmptyObservers indicates that MultiObserver was called without observers
	// or received an empty nested multi-observer.
	ErrEmptyObservers = errors.New("dlq: multi observer requires at least one observer")

	// ErrNilRedriver indicates that a nil redriver (including a typed-nil) was supplied.
	ErrNilRedriver = errors.New("dlq: redriver is nil")

	// ErrNilDB indicates that a nil database handle (including a typed-nil) was supplied.
	ErrNilDB = errors.New("dlq: database handle is nil")

	// ErrNilTx indicates that a nil transaction was supplied.
	ErrNilTx = errors.New("dlq: transaction is nil")

	// ErrNilContext indicates that a nil context was supplied.
	ErrNilContext = errors.New("dlq: context is nil")

	// ErrInvalidTableName indicates that a table identifier failed validation.
	ErrInvalidTableName = errors.New("dlq: invalid table name")

	// ErrEmptyBatch indicates that RecordBatch was called with no entries.
	ErrEmptyBatch = errors.New("dlq: entry batch is empty")
)
