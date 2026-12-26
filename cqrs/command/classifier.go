package command

import "context"

// ErrorClassifierMiddleware maps non-nil errors returned by next through fn
// (for example wrapping domain sentinels with Reject so outer observers,
// WithOnRejected, and WithStrictOpaqueDispatch recognize them). Returning nil
// from fn preserves the original error. When next returns nil, fn is not called.
// A nil fn returns ErrNilErrorClassifier.
//
// Mount ErrorClassifierMiddleware outside RetryMiddleware so transient errors
// matched by RetryIf are retried before final failure classification, and inside
// ObservabilityMiddleware and DisallowNestedCommandMiddleware so outer observers
// see classified rejections.
func ErrorClassifierMiddleware(fn func(error) error) (Middleware, error) {
	if fn == nil {
		return nil, ErrNilErrorClassifier
	}
	return func(next UntypedFunc) UntypedFunc {
		return func(ctx context.Context, cmd any) error {
			err := next(ctx, cmd)
			if err == nil {
				return nil
			}
			if mapped := fn(err); mapped != nil {
				return mapped
			}
			return err
		}
	}, nil
}
