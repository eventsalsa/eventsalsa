package kek

import (
	"bytes"
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"eventsalsa.dev/encryption"
	"eventsalsa.dev/encryption/internal/cachectl"
)

type countingKeyring struct {
	activeID    string
	wrapCalls   atomic.Int32
	unwrapCalls atomic.Int32
}

func (k *countingKeyring) ActiveKeyID() string {
	return k.activeID
}

func (k *countingKeyring) Wrap(_ context.Context, dek, aad []byte) (kekID string, encryptedDEK []byte, err error) {
	k.wrapCalls.Add(1)
	out := make([]byte, 0, len(dek)+len(aad))
	out = append(out, dek...)
	out = append(out, aad...)
	return k.activeID, out, nil
}

func (k *countingKeyring) Unwrap(_ context.Context, kekID string, encryptedDEK, aad []byte) ([]byte, error) {
	k.unwrapCalls.Add(1)
	if kekID != k.activeID {
		return nil, encryption.ErrKeyNotFound
	}
	if len(encryptedDEK) < len(aad) || !bytes.Equal(encryptedDEK[len(encryptedDEK)-len(aad):], aad) {
		return nil, encryption.ErrDecryption
	}
	out := make([]byte, len(encryptedDEK)-len(aad))
	copy(out, encryptedDEK[:len(encryptedDEK)-len(aad)])
	return out, nil
}

func (k *countingKeyring) Rewrap(ctx context.Context, fromKEKID, toKEKID string, encryptedDEK, sourceAAD, targetAAD []byte) ([]byte, error) {
	dek, err := k.Unwrap(ctx, fromKEKID, encryptedDEK, sourceAAD)
	if err != nil {
		return nil, err
	}
	_, out, err := k.Wrap(ctx, dek, targetAAD)
	return out, err
}

func TestCachingKeyringValidation(t *testing.T) {
	t.Parallel()

	inner := &countingKeyring{activeID: "k1"}
	if _, err := NewCachingKeyring(nil, CacheConfig{TTL: time.Minute, MaxEntries: 10}); !errors.Is(err, encryption.ErrInvalidConfig) {
		t.Fatalf("nil inner: err = %v, want ErrInvalidConfig", err)
	}
	if _, err := NewCachingKeyring(inner, CacheConfig{TTL: 0, MaxEntries: 10}); !errors.Is(err, encryption.ErrInvalidConfig) {
		t.Fatalf("zero TTL: err = %v, want ErrInvalidConfig", err)
	}
	if _, err := NewCachingKeyring(inner, CacheConfig{TTL: time.Minute, MaxEntries: 0}); !errors.Is(err, encryption.ErrInvalidConfig) {
		t.Fatalf("zero MaxEntries: err = %v, want ErrInvalidConfig", err)
	}
}

func TestCachingKeyringHitMissAndDefensiveCopy(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	inner := &countingKeyring{activeID: "k1"}
	cache, err := NewCachingKeyring(inner, CacheConfig{TTL: 5 * time.Minute, MaxEntries: 2})
	if err != nil {
		t.Fatal(err)
	}
	defer cache.Close()

	now := time.Date(2026, 10, 15, 12, 0, 0, 0, time.UTC)
	cache.now = func() time.Time { return now }

	dek := []byte("0123456789abcdef0123456789abcdef")
	aad := []byte("user:u-1:1")

	// Wrap populates the cache.
	kekID, encDEK, err := cache.Wrap(ctx, dek, aad)
	if err != nil {
		t.Fatalf("Wrap: %v", err)
	}
	if kekID != "k1" {
		t.Fatalf("kekID = %q, want k1", kekID)
	}

	// First Unwrap hits the cache (0 inner unwrap calls).
	got1, err := cache.Unwrap(ctx, "k1", encDEK, aad)
	if err != nil {
		t.Fatalf("Unwrap 1: %v", err)
	}
	if inner.unwrapCalls.Load() != 0 {
		t.Fatalf("unwrapCalls = %d, want 0 (cache hit from Wrap)", inner.unwrapCalls.Load())
	}

	// Scrubbing the returned slice must NOT corrupt the cached copy!
	encryption.ZeroBytes(got1)

	got2, err := cache.Unwrap(ctx, "k1", encDEK, aad)
	if err != nil {
		t.Fatalf("Unwrap 2: %v", err)
	}
	if !bytes.Equal(got2, dek) {
		t.Fatalf("cached DEK was corrupted by caller ZeroBytes: got %x, want %x", got2, dek)
	}

	// Advance clock past TTL -> cache miss triggers inner.Unwrap.
	now = now.Add(6 * time.Minute)
	got3, err := cache.Unwrap(ctx, "k1", encDEK, aad)
	if err != nil {
		t.Fatalf("Unwrap after TTL expiry: %v", err)
	}
	if inner.unwrapCalls.Load() != 1 {
		t.Fatalf("unwrapCalls = %d, want 1 after TTL expiry", inner.unwrapCalls.Load())
	}
	if !bytes.Equal(got3, dek) {
		t.Fatalf("got %x, want %x", got3, dek)
	}
}

func TestCachingKeyringLRUEvictionAndClose(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	inner := &countingKeyring{activeID: "k1"}
	cache, err := NewCachingKeyring(inner, CacheConfig{TTL: time.Hour, MaxEntries: 2})
	if err != nil {
		t.Fatal(err)
	}

	dek1 := []byte("11111111111111111111111111111111")
	dek2 := []byte("22222222222222222222222222222222")
	dek3 := []byte("33333333333333333333333333333333")
	aad := []byte("aad")

	_, enc1, err := cache.Wrap(ctx, dek1, aad)
	if err != nil {
		t.Fatal(err)
	}
	_, enc2, err := cache.Wrap(ctx, dek2, aad)
	if err != nil {
		t.Fatal(err)
	}

	// Touch enc1 so enc2 becomes the least-recently-used.
	if _, err := cache.Unwrap(ctx, "k1", enc1, aad); err != nil {
		t.Fatal(err)
	}

	// Wrapping dek3 evicts enc2.
	if _, _, err := cache.Wrap(ctx, dek3, aad); err != nil {
		t.Fatal(err)
	}

	// enc1 should still be cached (0 inner unwraps).
	if _, err := cache.Unwrap(ctx, "k1", enc1, aad); err != nil {
		t.Fatal(err)
	}
	if inner.unwrapCalls.Load() != 0 {
		t.Fatalf("enc1 should be a cache hit, got %d inner unwraps", inner.unwrapCalls.Load())
	}

	// enc2 was evicted (triggers 1 inner unwrap).
	if _, err := cache.Unwrap(ctx, "k1", enc2, aad); err != nil {
		t.Fatal(err)
	}
	if inner.unwrapCalls.Load() != 1 {
		t.Fatalf("enc2 should be a cache miss, got %d inner unwraps", inner.unwrapCalls.Load())
	}

	cache.Invalidate()
	if _, err := cache.Unwrap(ctx, "k1", enc1, aad); err != nil {
		t.Fatal(err)
	}
	if inner.unwrapCalls.Load() != 2 {
		t.Fatalf("after Invalidate, enc1 should miss, got %d inner unwraps", inner.unwrapCalls.Load())
	}

	cache.Close()
	if _, err := cache.Unwrap(ctx, "k1", enc1, aad); !errors.Is(err, encryption.ErrSessionClosed) {
		t.Fatalf("Unwrap after Close: err = %v, want ErrSessionClosed", err)
	}
	if _, _, err := cache.Wrap(ctx, dek1, aad); !errors.Is(err, encryption.ErrSessionClosed) {
		t.Fatalf("Wrap after Close: err = %v, want ErrSessionClosed", err)
	}
}

type gatingKeyring struct {
	countingKeyring
	gateWrap   atomic.Bool
	gateUnwrap atomic.Bool
	once       sync.Once
	entered    chan struct{}
	release    chan struct{}
}

func newGatingKeyring(activeID string) *gatingKeyring {
	return &gatingKeyring{
		countingKeyring: countingKeyring{activeID: activeID},
		entered:         make(chan struct{}),
		release:         make(chan struct{}),
	}
}

func (k *gatingKeyring) Wrap(ctx context.Context, dek, aad []byte) (kekID string, encryptedDEK []byte, err error) {
	if k.gateWrap.Load() {
		k.once.Do(func() { close(k.entered) })
		<-k.release
	}
	return k.countingKeyring.Wrap(ctx, dek, aad)
}

func (k *gatingKeyring) Unwrap(ctx context.Context, kekID string, encryptedDEK, aad []byte) ([]byte, error) {
	if k.gateUnwrap.Load() {
		k.once.Do(func() { close(k.entered) })
		<-k.release
	}
	return k.countingKeyring.Unwrap(ctx, kekID, encryptedDEK, aad)
}

func TestCachingKeyringInvalidateDuringInflightUnwrap(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	inner := newGatingKeyring("k1")
	cache, err := NewCachingKeyring(inner, CacheConfig{TTL: time.Hour, MaxEntries: 4})
	if err != nil {
		t.Fatal(err)
	}
	defer cache.Close()

	dek := []byte("0123456789abcdef0123456789abcdef")
	aad := []byte("user:u-1:1")
	_, encDEK, err := inner.countingKeyring.Wrap(ctx, dek, aad)
	if err != nil {
		t.Fatal(err)
	}

	inner.gateUnwrap.Store(true)
	type unwrapResult struct {
		dek []byte
		err error
	}
	done := make(chan unwrapResult, 1)
	go func() {
		got, unwrapErr := cache.Unwrap(ctx, "k1", encDEK, aad)
		done <- unwrapResult{dek: got, err: unwrapErr}
	}()

	<-inner.entered
	cache.Invalidate()
	inner.gateUnwrap.Store(false)
	close(inner.release)

	res := <-done
	if res.err != nil {
		t.Fatalf("in-flight Unwrap: %v", res.err)
	}
	if !bytes.Equal(res.dek, dek) {
		t.Fatalf("in-flight Unwrap DEK = %x, want %x", res.dek, dek)
	}

	// Because Invalidate ran while the first Unwrap was in flight, the cache
	// remains empty and the next Unwrap must hit inner.Unwrap again.
	got, err := cache.Unwrap(ctx, "k1", encDEK, aad)
	if err != nil {
		t.Fatalf("post-invalidate Unwrap: %v", err)
	}
	if !bytes.Equal(got, dek) {
		t.Fatalf("post-invalidate Unwrap DEK = %x, want %x", got, dek)
	}
	if inner.unwrapCalls.Load() != 2 {
		t.Fatalf("unwrapCalls = %d, want 2 (stale in-flight result skipped)", inner.unwrapCalls.Load())
	}
}

func TestCachingKeyringInvalidateDuringInflightWrap(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	inner := newGatingKeyring("k1")
	cache, err := NewCachingKeyring(inner, CacheConfig{TTL: time.Hour, MaxEntries: 4})
	if err != nil {
		t.Fatal(err)
	}
	defer cache.Close()

	dek := []byte("abcdef0123456789abcdef0123456789")
	aad := []byte("user:u-2:1")

	inner.gateWrap.Store(true)
	type wrapResult struct {
		kekID  string
		encDEK []byte
		err    error
	}
	done := make(chan wrapResult, 1)
	go func() {
		kekID, encDEK, wrapErr := cache.Wrap(ctx, dek, aad)
		done <- wrapResult{kekID: kekID, encDEK: encDEK, err: wrapErr}
	}()

	<-inner.entered
	cache.Invalidate()
	inner.gateWrap.Store(false)
	close(inner.release)

	res := <-done
	if res.err != nil {
		t.Fatalf("in-flight Wrap: %v", res.err)
	}

	// Because Invalidate ran while Wrap was in flight, the cache remains empty.
	got, err := cache.Unwrap(ctx, res.kekID, res.encDEK, aad)
	if err != nil {
		t.Fatalf("post-invalidate Unwrap: %v", err)
	}
	if !bytes.Equal(got, dek) {
		t.Fatalf("post-invalidate Unwrap DEK = %x, want %x", got, dek)
	}
	if inner.unwrapCalls.Load() != 1 {
		t.Fatalf("unwrapCalls = %d, want 1 (stale in-flight wrap skipped)", inner.unwrapCalls.Load())
	}
}

func TestCachingKeyringDeferredPut(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	inner := &countingKeyring{activeID: "k1"}
	cache, err := NewCachingKeyring(inner, CacheConfig{TTL: time.Hour, MaxEntries: 4})
	if err != nil {
		t.Fatal(err)
	}
	defer cache.Close()

	dek := []byte("fedcba9876543210fedcba9876543210")
	aad1 := []byte("user:deferred:1")

	var pending1 cachectl.PendingPut
	kekID1, enc1, err := cache.Wrap(cachectl.WithDeferredPut(ctx, &pending1), dek, aad1)
	if err != nil {
		t.Fatalf("deferred Wrap 1: %v", err)
	}
	if _, err := cache.Unwrap(ctx, kekID1, enc1, aad1); err != nil {
		t.Fatalf("Unwrap before Commit: %v", err)
	}
	if inner.unwrapCalls.Load() != 1 {
		t.Fatalf("unwrapCalls before Commit = %d, want 1", inner.unwrapCalls.Load())
	}

	// Commit populates the cache when no Invalidate ran since Wrap.
	pending1.Commit(dek)
	if _, err := cache.Unwrap(ctx, kekID1, enc1, aad1); err != nil {
		t.Fatalf("Unwrap after Commit: %v", err)
	}
	if inner.unwrapCalls.Load() != 1 {
		t.Fatalf("unwrapCalls after Commit = %d, want 1 (cache hit)", inner.unwrapCalls.Load())
	}

	// Invalidate between deferred Wrap and Commit causes Commit to skip insertion.
	aad2 := []byte("user:deferred:2")
	var pending2 cachectl.PendingPut
	kekID2, enc2, err := cache.Wrap(cachectl.WithDeferredPut(ctx, &pending2), dek, aad2)
	if err != nil {
		t.Fatalf("deferred Wrap 2: %v", err)
	}
	cache.Invalidate()
	pending2.Commit(dek)
	if _, err := cache.Unwrap(ctx, kekID2, enc2, aad2); err != nil {
		t.Fatalf("Unwrap after invalidated Commit: %v", err)
	}
	if inner.unwrapCalls.Load() != 2 {
		t.Fatalf("unwrapCalls after invalidated Commit = %d, want 2 (cache miss)", inner.unwrapCalls.Load())
	}
}

func TestCachingKeyringSingleEntryAndUpdateRefresh(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	inner := &countingKeyring{activeID: "k1"}
	cache, err := NewCachingKeyring(inner, CacheConfig{TTL: 5 * time.Minute, MaxEntries: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer cache.Close()

	now := time.Date(2026, 10, 15, 12, 0, 0, 0, time.UTC)
	cache.now = func() time.Time { return now }

	dek1 := []byte("11111111111111111111111111111111")
	dek2 := []byte("22222222222222222222222222222222")
	aad := []byte("aad")

	_, enc1, err := cache.Wrap(ctx, dek1, aad)
	if err != nil {
		t.Fatal(err)
	}

	// Re-inserting existing key updates TTL and keeps head/tail consistent.
	now = now.Add(4 * time.Minute)
	cache.put(computeCacheKey("k1", enc1, aad), dek1, cache.epoch)
	now = now.Add(2 * time.Minute)
	got, err := cache.Unwrap(ctx, "k1", enc1, aad)
	if err != nil {
		t.Fatal(err)
	}
	if inner.unwrapCalls.Load() != 0 {
		t.Fatalf("unwrapCalls = %d, want 0 after TTL refresh", inner.unwrapCalls.Load())
	}
	if !bytes.Equal(got, dek1) {
		t.Fatalf("got %x, want %x", got, dek1)
	}

	// Inserting a second key evicts the sole entry (head == tail).
	if _, _, err := cache.Wrap(ctx, dek2, aad); err != nil {
		t.Fatal(err)
	}
	if _, err := cache.Unwrap(ctx, "k1", enc1, aad); err != nil {
		t.Fatal(err)
	}
	if inner.unwrapCalls.Load() != 1 {
		t.Fatalf("unwrapCalls = %d, want 1 after single-entry eviction", inner.unwrapCalls.Load())
	}

	cache.Invalidate()
	if cache.head != nil || cache.tail != nil || len(cache.items) != 0 {
		t.Fatalf("expected empty list and map after Invalidate: head=%v tail=%v items=%d", cache.head, cache.tail, len(cache.items))
	}
}
