package messaging

import (
	"errors"
	"fmt"
)

// ErrPermanent marks deterministic decoding or contract errors that must skip retries.
var ErrPermanent = errors.New("messaging: permanent failure")

// Permanent wraps err so router retry middleware routes the message directly to TopicPoison.
func Permanent(err error) error {
	if err == nil || errors.Is(err, ErrPermanent) {
		return err
	}
	return fmt.Errorf("%w: %w", ErrPermanent, err)
}

// IsPermanent reports whether err (or any wrapped cause) is marked permanent.
func IsPermanent(err error) bool {
	return errors.Is(err, ErrPermanent)
}
