package dlq

import (
	"fmt"
	"time"
)

// RedriveOptions holds resolved options for a Redrive or RedriveTx operation.
type RedriveOptions struct {
	Actor            string
	Note             string
	LeaseDuration    time.Duration
	ScrubPayload     bool
	leaseDurationSet bool
}

// RedriveOption configures a Redrive or RedriveTx call.
type RedriveOption func(*RedriveOptions)

// WithActor records the operator or automation identifier performing the redrive.
func WithActor(actor string) RedriveOption {
	return func(o *RedriveOptions) {
		o.Actor = actor
	}
}

// WithNote records an audit note on the resulting archive entry.
func WithNote(note string) RedriveOption {
	return func(o *RedriveOptions) {
		o.Note = note
	}
}

// WithScrubPayload clears the payload bytes and records payload_scrubbed_at
// when archiving a successfully redriven entry.
func WithScrubPayload(scrub bool) RedriveOption {
	return func(o *RedriveOptions) {
		o.ScrubPayload = scrub
	}
}

// WithLeaseDuration overrides the store's default lease duration for the claim.
// The duration must be strictly positive.
func WithLeaseDuration(d time.Duration) RedriveOption {
	return func(o *RedriveOptions) {
		o.LeaseDuration = d
		o.leaseDurationSet = true
	}
}

// ApplyRedriveOptions applies opts in order and validates invariants.
// Nil options and non-positive WithLeaseDuration values return ErrInvalidOption.
func ApplyRedriveOptions(opts ...RedriveOption) (RedriveOptions, error) {
	var resolved RedriveOptions
	for i, opt := range opts {
		if opt == nil {
			return RedriveOptions{}, fmt.Errorf("%w: redrive option at index %d is nil", ErrInvalidOption, i)
		}
		opt(&resolved)
		if resolved.leaseDurationSet && resolved.LeaseDuration <= 0 {
			return RedriveOptions{}, fmt.Errorf("%w: lease duration must be > 0 (got %s)", ErrInvalidOption, resolved.LeaseDuration)
		}
	}
	return resolved, nil
}

// ResolveOptions configures a manual Resolve operation.
type ResolveOptions struct {
	Actor        string
	Note         string
	ScrubPayload bool
}

// DiscardOptions configures a manual Discard operation.
type DiscardOptions struct {
	Actor        string
	Note         string
	ScrubPayload bool
}
