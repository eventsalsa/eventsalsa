package acl

import "errors"

var (
	// ErrEmptyCommand indicates a nil Protobuf command reached an Ordering ACL adapter.
	ErrEmptyCommand = errors.New("ordering acl: command cannot be nil")
	// ErrInvalidPaymentEvent indicates a foreign Payments integration payload was malformed.
	ErrInvalidPaymentEvent = errors.New("ordering acl: invalid payment integration event")
	// ErrUnsupportedEvent indicates an unknown Ordering domain event type.
	ErrUnsupportedEvent = errors.New("ordering acl: unsupported ordering domain event")
)
