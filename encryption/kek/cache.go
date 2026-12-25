package kek

import (
	"context"
	"crypto/sha256"
	"fmt"
	"strconv"
	"sync"
	"time"

	"eventsalsa.dev/encryption"
	"eventsalsa.dev/encryption/internal/cachectl"
)

// CacheConfig configures a CachingKeyring.
type CacheConfig struct {
	// TTL is the maximum duration a decrypted DEK remains valid in the cache.
	// Must be positive.
	TTL time.Duration

	// MaxEntries is the maximum number of decrypted DEKs held in memory at once.
	// When exceeded, the least-recently-used entry is evicted and zeroed.
	// Must be positive.
	MaxEntries int
}

type cacheEntry struct {
	expiresAt time.Time
	prev      *cacheEntry
	next      *cacheEntry
	dek       []byte
	key       [32]byte
}

// CachingKeyring decorates a Keyring with a bounded, TTL-expiring LRU cache of
// unwrapped DEKs to minimize remote KMS RPC latency, costs, and rate limits.
//
// All cached DEK slices are defensive copies and are scrubbed from memory via
// encryption.ZeroBytes upon TTL expiration, LRU eviction, Invalidate, or Close.
type CachingKeyring struct {
	inner      Keyring
	now        func() time.Time
	items      map[[32]byte]*cacheEntry
	head       *cacheEntry
	tail       *cacheEntry
	ttl        time.Duration
	maxEntries int
	epoch      uint64
	mu         sync.Mutex
	closed     bool
}

// NewCachingKeyring wraps inner with an in-memory LRU DEK cache.
func NewCachingKeyring(inner Keyring, cfg CacheConfig) (*CachingKeyring, error) {
	if inner == nil {
		return nil, fmt.Errorf("kek cache: inner keyring is nil: %w", encryption.ErrInvalidConfig)
	}
	if cfg.TTL <= 0 {
		return nil, fmt.Errorf("kek cache: TTL must be positive: %w", encryption.ErrInvalidConfig)
	}
	if cfg.MaxEntries <= 0 {
		return nil, fmt.Errorf("kek cache: MaxEntries must be positive: %w", encryption.ErrInvalidConfig)
	}

	return &CachingKeyring{
		inner:      inner,
		ttl:        cfg.TTL,
		maxEntries: cfg.MaxEntries,
		now:        time.Now,
		items:      make(map[[32]byte]*cacheEntry),
	}, nil
}

// ActiveKeyID returns the active KEK identifier from the underlying keyring.
func (c *CachingKeyring) ActiveKeyID() string {
	return c.inner.ActiveKeyID()
}

// Wrap delegates DEK wrapping to the underlying keyring and populates the cache
// with a defensive copy of the plaintext DEK unless ctx requests deferred
// caching via internal/cachectl. If Invalidate or Close runs while the
// underlying Wrap is in flight, the cache write is skipped.
func (c *CachingKeyring) Wrap(ctx context.Context, dek, aad []byte) (kekID string, encryptedDEK []byte, err error) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return "", nil, encryption.ErrSessionClosed
	}
	epoch := c.epoch
	c.mu.Unlock()

	kekID, encryptedDEK, err = c.inner.Wrap(ctx, dek, aad)
	if err != nil {
		return "", nil, err
	}

	cacheKey := computeCacheKey(kekID, encryptedDEK, aad)
	if pending, ok := cachectl.DeferredPutFromContext(ctx); ok {
		pending.Add(func(d []byte) {
			c.put(cacheKey, d, epoch)
		})
		return kekID, encryptedDEK, nil
	}
	c.put(cacheKey, dek, epoch)

	return kekID, encryptedDEK, nil
}

// Unwrap returns a defensive copy of the plaintext DEK from the cache on a hit,
// or delegates to the underlying keyring and caches the result on a miss. If
// Invalidate or Close runs while the underlying Unwrap is in flight, the
// returned DEK is not inserted into the cache.
func (c *CachingKeyring) Unwrap(ctx context.Context, kekID string, encryptedDEK, aad []byte) ([]byte, error) {
	cacheKey := computeCacheKey(kekID, encryptedDEK, aad)

	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil, encryption.ErrSessionClosed
	}
	if dek, ok := c.getLocked(cacheKey); ok {
		c.mu.Unlock()
		return dek, nil
	}
	epoch := c.epoch
	c.mu.Unlock()

	dek, err := c.inner.Unwrap(ctx, kekID, encryptedDEK, aad)
	if err != nil {
		return nil, err
	}

	c.put(cacheKey, dek, epoch)
	return dek, nil
}

// Rewrap delegates DEK rewrapping to the underlying keyring.
func (c *CachingKeyring) Rewrap(ctx context.Context, fromKEKID, toKEKID string, encryptedDEK, sourceAAD, targetAAD []byte) ([]byte, error) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil, encryption.ErrSessionClosed
	}
	c.mu.Unlock()

	return c.inner.Rewrap(ctx, fromKEKID, toKEKID, encryptedDEK, sourceAAD, targetAAD)
}

// Invalidate scrubs and removes all currently cached DEKs from memory and
// advances the invalidation epoch so in-flight operations started earlier
// cannot repopulate the cache.
func (c *CachingKeyring) Invalidate() {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.epoch++
	c.clearLocked()
}

// Close scrubs all cached DEKs from memory, advances the invalidation epoch,
// and marks the CachingKeyring as closed.
func (c *CachingKeyring) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.epoch++
	c.clearLocked()
	c.closed = true
}

func (c *CachingKeyring) getLocked(key [32]byte) ([]byte, bool) {
	entry, ok := c.items[key]
	if !ok {
		return nil, false
	}
	if !c.now().Before(entry.expiresAt) {
		c.removeEntryLocked(entry)
		return nil, false
	}

	c.moveToFrontLocked(entry)
	out := make([]byte, len(entry.dek))
	copy(out, entry.dek)
	return out, true
}

func (c *CachingKeyring) put(key [32]byte, dek []byte, epoch uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.closed || c.epoch != epoch {
		return
	}

	now := c.now()

	if entry, ok := c.items[key]; ok {
		encryption.ZeroBytes(entry.dek)
		entry.dek = make([]byte, len(dek))
		copy(entry.dek, dek)
		entry.expiresAt = now.Add(c.ttl)
		c.moveToFrontLocked(entry)
		return
	}

	// Evict least-recently-used entries from the tail while at capacity.
	for len(c.items) >= c.maxEntries {
		if c.tail == nil {
			break
		}
		c.removeEntryLocked(c.tail)
	}

	dekCopy := make([]byte, len(dek))
	copy(dekCopy, dek)

	entry := &cacheEntry{
		key:       key,
		dek:       dekCopy,
		expiresAt: now.Add(c.ttl),
	}
	c.pushFrontLocked(entry)
	c.items[key] = entry
}

func (c *CachingKeyring) pushFrontLocked(entry *cacheEntry) {
	entry.prev = nil
	entry.next = c.head
	if c.head != nil {
		c.head.prev = entry
	} else {
		c.tail = entry
	}
	c.head = entry
}

func (c *CachingKeyring) unlinkLocked(entry *cacheEntry) {
	if entry.prev != nil {
		entry.prev.next = entry.next
	} else {
		c.head = entry.next
	}
	if entry.next != nil {
		entry.next.prev = entry.prev
	} else {
		c.tail = entry.prev
	}
	entry.prev = nil
	entry.next = nil
}

func (c *CachingKeyring) moveToFrontLocked(entry *cacheEntry) {
	if c.head == entry {
		return
	}
	c.unlinkLocked(entry)
	c.pushFrontLocked(entry)
}

func (c *CachingKeyring) removeEntryLocked(entry *cacheEntry) {
	c.unlinkLocked(entry)
	encryption.ZeroBytes(entry.dek)
	entry.dek = nil
	delete(c.items, entry.key)
}

func (c *CachingKeyring) clearLocked() {
	for entry := c.head; entry != nil; {
		next := entry.next
		c.removeEntryLocked(entry)
		entry = next
	}
}

func computeCacheKey(kekID string, encryptedDEK, aad []byte) [32]byte {
	h := sha256.New()
	var lenBuf [24]byte
	h.Write(strconv.AppendInt(lenBuf[:0], int64(len(kekID)), 10))
	h.Write([]byte{':'})
	h.Write([]byte(kekID))
	h.Write([]byte{'|'})
	h.Write(strconv.AppendInt(lenBuf[:0], int64(len(aad)), 10))
	h.Write([]byte{':'})
	h.Write(aad)
	h.Write([]byte{'|'})
	h.Write(encryptedDEK)

	var sum [32]byte
	h.Sum(sum[:0])
	return sum
}
