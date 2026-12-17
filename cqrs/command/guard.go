package command

import (
	"context"

	"eventsalsa.dev/cqrs/internal/cqrsutil"
)

// DisallowNestedCommandMiddleware rejects command execution when ctx already belongs to an
// enclosing active command scope, enforcing single-command write boundaries and returning
// ErrNestedCommand.
//
// Mount DisallowNestedCommandMiddleware outside RetryMiddleware and transaction middlewares
// so nested dispatches fail fast without retrying or opening nested transactions.
func DisallowNestedCommandMiddleware() Middleware {
	return func(next UntypedFunc) UntypedFunc {
		return func(ctx context.Context, cmd any) error {
			if cqrsutil.IsNestedCommandScope(ctx) {
				return ErrNestedCommand
			}
			return next(ctx, cmd)
		}
	}
}
