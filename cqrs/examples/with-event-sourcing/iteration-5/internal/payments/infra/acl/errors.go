package acl

import "errors"

var (
	// ErrEmptyCommand indicates a nil Protobuf command reached a Payments ACL adapter.
	ErrEmptyCommand = errors.New("payments acl: command cannot be nil")
	// ErrUnsupportedEvent indicates an unknown Payments domain event type.
	ErrUnsupportedEvent = errors.New("payments acl: unsupported payment domain event")
)
