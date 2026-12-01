package acl

import "errors"

var (
	// ErrEmptyCommand indicates a nil Protobuf command reached a Payments ACL adapter.
	ErrEmptyCommand = errors.New("payments acl: command cannot be nil")
	// ErrInvalidOrderEvent indicates an external Ordering integration payload was malformed.
	ErrInvalidOrderEvent = errors.New("payments acl: invalid ordering integration event")
	// ErrUnsupportedEvent indicates a Payments domain event could not be mapped externally.
	ErrUnsupportedEvent = errors.New("payments acl: unsupported domain event")
)
