package persistence

import "errors"

var (
	// ErrNotFound indicates no persisted state record exists yet for the requested target ID.
	ErrNotFound = errors.New("persistence: state not found")

	// ErrConcurrencyConflict indicates an optimistic concurrency conflict during persistence.
	ErrConcurrencyConflict = errors.New("persistence: concurrency conflict")

	// ErrInvalidVersion indicates a loaded version was negative.
	ErrInvalidVersion = errors.New("persistence: version must be non-negative")

	// ErrNilAdapter indicates a zero-value Adapter was supplied to NewCommandHandler or ObserveAdapter.
	ErrNilAdapter = errors.New("persistence: adapter cannot be nil")

	// ErrNilObserver indicates an AdapterObserver with no callbacks was supplied to ObserveAdapter.
	ErrNilObserver = errors.New("persistence: adapter observer has no callbacks")

	// ErrNilRepository indicates a nil or typed-nil repository was supplied.
	ErrNilRepository = errors.New("persistence: repository cannot be nil")

	// ErrNilInitial indicates a nil Initial function was supplied on Decider.
	ErrNilInitial = errors.New("persistence: initial func cannot be nil")

	// ErrNilEvolve indicates a nil Evolve function was supplied on Decider.
	ErrNilEvolve = errors.New("persistence: evolve func cannot be nil")

	// ErrNilTargetID indicates a nil target ID extractor function was supplied.
	ErrNilTargetID = errors.New("persistence: idOf func cannot be nil")

	// ErrNilDecide indicates a nil decision function was supplied.
	ErrNilDecide = errors.New("persistence: decide func cannot be nil")

	// ErrEmptyTargetID indicates the extracted target identity was empty or whitespace.
	ErrEmptyTargetID = errors.New("persistence: target ID must not be blank")

	// ErrNilContext indicates a nil context.Context was supplied.
	ErrNilContext = errors.New("persistence: context cannot be nil")
)
