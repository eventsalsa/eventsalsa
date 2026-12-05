package subscribers

import "errors"

type permanentError struct {
	err error
}

func (e permanentError) Error() string   { return e.err.Error() }
func (e permanentError) Unwrap() error   { return e.err }
func (permanentError) IsPermanent() bool { return true }

// ErrInvalidEvent indicates a wire event lacked required fields or failed decoding.
var ErrInvalidEvent = errors.New("ordering subscribers: invalid event payload")

func markPermanent(err error) error {
	if err == nil {
		return nil
	}
	return permanentError{err: err}
}
