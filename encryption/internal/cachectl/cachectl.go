// Package cachectl coordinates deferred write-through caching between
// postgres.Store and kek.CachingKeyring so newly wrapped DEKs are only cached
// after the owning database transaction commits.
package cachectl

import "context"

type deferredPutKey struct{}

// PendingPut collects deferred cache insertions produced during Wrap calls.
// Callers invoke Commit with the original plaintext DEK only after the owning
// database transaction commits.
type PendingPut struct {
	puts []func([]byte)
}

// Add registers a deferred cache insertion function.
func (p *PendingPut) Add(fn func([]byte)) {
	p.puts = append(p.puts, fn)
}

// Commit invokes all registered deferred cache insertions with dek and clears
// the pending list.
func (p *PendingPut) Commit(dek []byte) {
	for _, fn := range p.puts {
		fn(dek)
	}
	p.puts = nil
}

// WithDeferredPut returns a context that directs CachingKeyring.Wrap to record
// cache insertions into p instead of populating the cache immediately.
// It panics if p is nil.
func WithDeferredPut(ctx context.Context, p *PendingPut) context.Context {
	if p == nil {
		panic("cachectl: pending put cannot be nil")
	}
	return context.WithValue(ctx, deferredPutKey{}, p)
}

// DeferredPutFromContext returns the PendingPut attached to ctx, if any.
func DeferredPutFromContext(ctx context.Context) (*PendingPut, bool) {
	p, ok := ctx.Value(deferredPutKey{}).(*PendingPut)
	return p, ok && p != nil
}
