package acl

import "errors"

var (
	// ErrEmptyCommand indicates a nil Protobuf command reached an ACL adapter.
	ErrEmptyCommand = errors.New("ordering acl: command cannot be nil")
	// ErrInvalidPaymentEvent indicates an external payment integration payload was malformed.
	ErrInvalidPaymentEvent = errors.New("ordering acl: invalid payment integration event")
	// ErrUnsupportedEvent indicates a domain event could not be mapped for external publication.
	ErrUnsupportedEvent = errors.New("ordering acl: unsupported domain event")
)
