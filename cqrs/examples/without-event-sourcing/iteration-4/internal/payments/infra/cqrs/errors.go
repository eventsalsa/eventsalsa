package cqrs

import "errors"

// ErrEmptyCommand indicates a nil Protobuf command was dispatched.
var ErrEmptyCommand = errors.New("payments cqrs: command cannot be nil")
