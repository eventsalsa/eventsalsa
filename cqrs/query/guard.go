package query

import (
	"context"

	"eventsalsa.dev/cqrs/internal/cqrsutil"
)

// DisallowInCommandMiddleware rejects query execution when ctx belongs to an active
// command scope, enforcing UI and reporting read isolation and returning ErrQueryInCommand.
//
// Mount DisallowInCommandMiddleware outside read-only transaction middlewares (such as
// MustQueryTxMiddleware) so queries invoked inside commands fail cleanly before opening
// database transactions.
func DisallowInCommandMiddleware() Middleware {
	return func(next UntypedFunc) UntypedFunc {
		return func(ctx context.Context, q any) (any, error) {
			if cqrsutil.InCommandScope(ctx) {
				return nil, ErrQueryInCommand
			}
			return next(ctx, q)
		}
	}
}
