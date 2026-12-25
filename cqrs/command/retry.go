package command

import (
	"context"
	"fmt"
	"math/rand/v2"
	"time"
)

const (
	defaultBaseBackoff = 10 * time.Millisecond
	defaultMaxBackoff  = 250 * time.Millisecond
)

// RetryConfig configures jittered exponential backoff in RetryMiddleware.
type RetryConfig struct {
	// RetryIf decides whether err triggers another attempt. Required.
	RetryIf func(error) bool

	// MaxAttempts sets the total number of attempts. Must be > 1.
	MaxAttempts int

	// BaseBackoff sets the initial jitter ceiling between attempts 1 and 2.
	// Must be >= 0. Defaults to min(10ms, MaxBackoff) when zero.
	BaseBackoff time.Duration

	// MaxBackoff caps computed backoff delays. Must be >= 0. Defaults to 250ms when zero.
	MaxBackoff time.Duration
}

// Validate checks that RetryConfig defines a non-nil RetryIf predicate, MaxAttempts > 1,
// non-negative backoff bounds, and an effective BaseBackoff <= MaxBackoff after applying
// defaults to unset (zero) bounds.
func (c RetryConfig) Validate() error {
	_, _, _, _, err := resolveRetryParams(c)
	return err
}

// RetryMiddleware validates cfg and wraps command execution with full-jitter exponential
// backoff retries whenever cfg.RetryIf returns true. Respects ctx cancellation before
// attempts and during sleeps. Callers must pass a non-nil ctx.
func RetryMiddleware(cfg RetryConfig) (Middleware, error) {
	maxAttempts, retryIf, base, maxBackoff, err := resolveRetryParams(cfg)
	if err != nil {
		return nil, err
	}

	return func(next UntypedFunc) UntypedFunc {
		return func(ctx context.Context, cmd any) error {
			for attempt := 1; attempt <= maxAttempts; attempt++ {
				if ctxErr := ctx.Err(); ctxErr != nil {
					return ctxErr
				}
				err := next(ctx, cmd)
				if err == nil || attempt == maxAttempts || !retryIf(err) {
					return err
				}
				if waitErr := waitRetryDelay(ctx, jitteredDelay(attempt, base, maxBackoff)); waitErr != nil {
					return waitErr
				}
			}
			return nil
		}
	}, nil
}

func resolveRetryParams(cfg RetryConfig) (maxAttempts int, retryIf func(error) bool, base, maxBackoff time.Duration, err error) {
	if cfg.RetryIf == nil {
		return 0, nil, 0, 0, fmt.Errorf("%w: RetryIf cannot be nil", ErrInvalidRetryConfig)
	}
	if cfg.MaxAttempts <= 1 {
		return 0, nil, 0, 0, fmt.Errorf("%w: MaxAttempts must be > 1, got %d", ErrInvalidRetryConfig, cfg.MaxAttempts)
	}
	if cfg.BaseBackoff < 0 {
		return 0, nil, 0, 0, fmt.Errorf("%w: BaseBackoff must be >= 0, got %s", ErrInvalidRetryConfig, cfg.BaseBackoff)
	}
	if cfg.MaxBackoff < 0 {
		return 0, nil, 0, 0, fmt.Errorf("%w: MaxBackoff must be >= 0, got %s", ErrInvalidRetryConfig, cfg.MaxBackoff)
	}

	maxBackoff = cfg.MaxBackoff
	if maxBackoff == 0 {
		maxBackoff = defaultMaxBackoff
	}
	base = cfg.BaseBackoff
	if base == 0 {
		base = min(defaultBaseBackoff, maxBackoff)
	}
	if base > maxBackoff {
		return 0, nil, 0, 0, fmt.Errorf("%w: BaseBackoff (%s) exceeds MaxBackoff (%s)", ErrInvalidRetryConfig, base, maxBackoff)
	}
	return cfg.MaxAttempts, cfg.RetryIf, base, maxBackoff, nil
}

func waitRetryDelay(ctx context.Context, delay time.Duration) error {
	if delay <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(delay)
	select {
	case <-ctx.Done():
		timer.Stop()
		return ctx.Err()
	case <-timer.C:
		return ctx.Err()
	}
}

func jitteredDelay(attempt int, base, maxBackoff time.Duration) time.Duration {
	shift := max(attempt-1, 0)
	if shift > 30 {
		shift = 30
	}

	ceiling := base
	for i := 0; i < shift; i++ {
		if ceiling >= maxBackoff/2 {
			ceiling = maxBackoff
			break
		}
		ceiling *= 2
	}
	if ceiling <= 0 {
		return 0
	}
	// #nosec G404,G115 -- backoff jitter is non-cryptographic; ceiling is in [1, math.MaxInt64] so result fits in [0, ceiling]
	return time.Duration(rand.Uint64N(uint64(ceiling) + 1)) //nolint:gosec // G404,G115: backoff jitter is non-cryptographic; ceiling is in [1, math.MaxInt64]
}
