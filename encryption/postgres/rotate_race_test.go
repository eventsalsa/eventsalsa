//go:build integration

package postgres_test

import (
	"bytes"
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"eventsalsa.dev/encryption"
	"eventsalsa.dev/encryption/cipher/aesgcm"
	"eventsalsa.dev/encryption/envelope"
	"eventsalsa.dev/encryption/kek"
	"eventsalsa.dev/encryption/kek/local"
	"eventsalsa.dev/encryption/postgres"
)

type barrierWrapper struct {
	kek.Wrapper
	target  int32
	arrived atomic.Int32
	release chan struct{}
	once    sync.Once
}

func newBarrierWrapper(base kek.Wrapper, target int32) *barrierWrapper {
	return &barrierWrapper{
		Wrapper: base,
		target:  target,
		release: make(chan struct{}),
	}
}

func (b *barrierWrapper) Wrap(ctx context.Context, dek, aad []byte) ([]byte, error) {
	if b.arrived.Add(1) == b.target {
		b.once.Do(func() { close(b.release) })
	}
	select {
	case <-b.release:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return b.Wrapper.Wrap(ctx, dek, aad)
}

func newGatedCachedStore(t *testing.T, seed byte) (gatedStore, plainStore *postgres.Store, spy *recordingGatingWrapper, cachedKR *kek.CachingKeyring) {
	t.Helper()

	base, err := local.NewWrapper("kek-1", makeSystemKey(seed))
	if err != nil {
		t.Fatal(err)
	}
	spy = newRecordingGatingWrapper(base)
	gatedKR, err := kek.NewKeyring("kek-1", spy)
	if err != nil {
		t.Fatal(err)
	}
	cachedKR, err = kek.NewCachingKeyring(gatedKR, kek.CacheConfig{TTL: time.Minute, MaxEntries: 64})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cachedKR.Close)

	plainKR, err := kek.NewKeyring("kek-1", base)
	if err != nil {
		t.Fatal(err)
	}

	c := aesgcm.New()
	return postgres.NewStore(envelope.New(cachedKR, c), postgres.Config{}),
		postgres.NewStore(envelope.New(plainKR, c), postgres.Config{}),
		spy,
		cachedKR
}

func TestRotateKey_CrossesDeleteAndCreate_PreservesFreshV1(t *testing.T) {
	db := setupPostgres(t)
	ctx := context.Background()

	runReplaceCase := func(t *testing.T, scopeID string, forceSameTimestamp bool) {
		t.Helper()
		gatedStore, plainStore, spy, cachedKR := newGatedCachedStore(t, 81)

		oldV1, err := plainStore.CreateKey(ctx, db, "gen", scopeID)
		if err != nil {
			t.Fatalf("CreateKey old v1: %v", err)
		}

		spy.resetGate()
		done := make(chan error, 1)
		go func() {
			_, rotateErr := gatedStore.RotateKey(ctx, db, "gen", scopeID)
			done <- rotateErr
		}()

		select {
		case <-spy.entered:
		case <-time.After(5 * time.Second):
			t.Fatal("RotateKey never entered Wrap")
		}

		if err := plainStore.DeleteKeys(ctx, db, "gen", scopeID); err != nil {
			close(spy.release)
			t.Fatalf("DeleteKeys: %v", err)
		}
		if !forceSameTimestamp {
			time.Sleep(2 * time.Millisecond)
		}
		freshV1, err := plainStore.CreateKey(ctx, db, "gen", scopeID)
		if err != nil {
			close(spy.release)
			t.Fatalf("CreateKey fresh v1: %v", err)
		}
		if forceSameTimestamp {
			if _, err := db.Exec(ctx,
				"UPDATE infrastructure.encryption_keys SET created_at = $1 WHERE scope = 'gen' AND scope_id = $2 AND key_version = 1",
				oldV1.CreatedAt, scopeID,
			); err != nil {
				close(spy.release)
				t.Fatalf("align fresh v1 created_at: %v", err)
			}
			freshV1.CreatedAt = oldV1.CreatedAt
		} else if freshV1.CreatedAt.Equal(oldV1.CreatedAt) {
			close(spy.release)
			t.Fatalf("expected distinct timestamps for fresh v1 (%v) and old v1 (%v)", freshV1.CreatedAt, oldV1.CreatedAt)
		}

		spy.armed.Store(false)
		close(spy.release)

		rotateErr := <-done
		if !errors.Is(rotateErr, encryption.ErrKeyConflict) {
			t.Fatalf("stale RotateKey err = %v, want ErrKeyConflict", rotateErr)
		}
		if errors.Is(rotateErr, encryption.ErrKeyNotFound) {
			t.Fatalf("stale RotateKey err = %v, must not wrap ErrKeyNotFound", rotateErr)
		}

		active, err := plainStore.GetActiveKey(ctx, db, "gen", scopeID)
		if err != nil {
			t.Fatalf("GetActiveKey fresh v1: %v", err)
		}
		if active.KeyVersion != 1 || active.RevokedAt != nil {
			t.Fatalf("active key = (version:%d, revoked:%v), want (1, nil)", active.KeyVersion, active.RevokedAt)
		}
		if !bytes.Equal(active.EncryptedDEK, freshV1.EncryptedDEK) {
			t.Fatal("fresh v1 encrypted_dek changed unexpectedly")
		}
		if !active.CreatedAt.Equal(freshV1.CreatedAt) {
			t.Fatalf("fresh v1 created_at = %v, want %v", active.CreatedAt, freshV1.CreatedAt)
		}
		if _, err := plainStore.GetKey(ctx, db, "gen", scopeID, 2); !errors.Is(err, encryption.ErrKeyNotFound) {
			t.Fatalf("GetKey v2 err = %v, want ErrKeyNotFound", err)
		}

		var rowCount int
		if err := db.QueryRow(ctx,
			"SELECT COUNT(*) FROM infrastructure.encryption_keys WHERE scope = 'gen' AND scope_id = $1",
			scopeID,
		).Scan(&rowCount); err != nil {
			t.Fatal(err)
		}
		if rowCount != 1 {
			t.Fatalf("rowCount = %d, want 1", rowCount)
		}

		encDEK, aad := spy.lastWrap()
		assertCacheMiss(t, ctx, cachedKR, spy, encDEK, aad)
	}

	t.Run("distinct_timestamp", func(t *testing.T) {
		runReplaceCase(t, "distinct", false)
	})

	t.Run("identical_timestamp", func(t *testing.T) {
		runReplaceCase(t, "identical", true)
	})

	t.Run("delete_without_recreate_returns_not_found", func(t *testing.T) {
		gatedStore, plainStore, spy, cachedKR := newGatedCachedStore(t, 82)

		if _, err := plainStore.CreateKey(ctx, db, "gen", "deleted"); err != nil {
			t.Fatalf("CreateKey: %v", err)
		}

		spy.resetGate()
		done := make(chan error, 1)
		go func() {
			_, rotateErr := gatedStore.RotateKey(ctx, db, "gen", "deleted")
			done <- rotateErr
		}()

		select {
		case <-spy.entered:
		case <-time.After(5 * time.Second):
			t.Fatal("RotateKey never entered Wrap")
		}

		if err := plainStore.DeleteKeys(ctx, db, "gen", "deleted"); err != nil {
			close(spy.release)
			t.Fatalf("DeleteKeys: %v", err)
		}
		spy.armed.Store(false)
		close(spy.release)

		if err := <-done; !errors.Is(err, encryption.ErrKeyNotFound) {
			t.Fatalf("RotateKey after DeleteKeys without recreate: err = %v, want ErrKeyNotFound", err)
		}

		var rowCount int
		if err := db.QueryRow(ctx,
			"SELECT COUNT(*) FROM infrastructure.encryption_keys WHERE scope = 'gen' AND scope_id = 'deleted'",
		).Scan(&rowCount); err != nil {
			t.Fatal(err)
		}
		if rowCount != 0 {
			t.Fatalf("rowCount = %d, want 0", rowCount)
		}

		encDEK, aad := spy.lastWrap()
		assertCacheMiss(t, ctx, cachedKR, spy, encDEK, aad)
	})
}

func TestRotateKey_ConcurrentSameVersion_WinnerCreatesV2LoserGetsConflict(t *testing.T) {
	db := setupPostgres(t)
	ctx := context.Background()

	t.Run("two_callers_deterministic", func(t *testing.T) {
		gatedStore, plainStore, spy, cachedKR := newGatedCachedStore(t, 83)

		if _, err := plainStore.CreateKey(ctx, db, "race-rot", "two"); err != nil {
			t.Fatalf("CreateKey: %v", err)
		}

		spy.resetGate()
		done := make(chan error, 1)
		go func() {
			_, rotateErr := gatedStore.RotateKey(ctx, db, "race-rot", "two")
			done <- rotateErr
		}()

		select {
		case <-spy.entered:
		case <-time.After(5 * time.Second):
			t.Fatal("loser RotateKey never entered Wrap")
		}

		winner, err := plainStore.RotateKey(ctx, db, "race-rot", "two")
		if err != nil {
			close(spy.release)
			t.Fatalf("winner RotateKey: %v", err)
		}
		if winner.KeyVersion != 2 {
			close(spy.release)
			t.Fatalf("winner KeyVersion = %d, want 2", winner.KeyVersion)
		}

		spy.armed.Store(false)
		close(spy.release)

		loserErr := <-done
		if !errors.Is(loserErr, encryption.ErrKeyConflict) {
			t.Fatalf("loser RotateKey err = %v, want ErrKeyConflict", loserErr)
		}
		if errors.Is(loserErr, encryption.ErrKeyNotFound) {
			t.Fatalf("loser RotateKey err = %v, must not wrap ErrKeyNotFound", loserErr)
		}

		v1, err := plainStore.GetKey(ctx, db, "race-rot", "two", 1)
		if err != nil {
			t.Fatalf("GetKey v1: %v", err)
		}
		if v1.RevokedAt == nil {
			t.Fatal("v1 should be revoked")
		}
		active, err := plainStore.GetActiveKey(ctx, db, "race-rot", "two")
		if err != nil {
			t.Fatalf("GetActiveKey: %v", err)
		}
		if active.KeyVersion != 2 || !bytes.Equal(active.EncryptedDEK, winner.EncryptedDEK) {
			t.Fatalf("active key mismatch: version=%d, want 2 with winner ciphertext", active.KeyVersion)
		}
		if _, err := plainStore.GetKey(ctx, db, "race-rot", "two", 3); !errors.Is(err, encryption.ErrKeyNotFound) {
			t.Fatalf("GetKey v3 err = %v, want ErrKeyNotFound", err)
		}

		encDEK, aad := spy.lastWrap()
		assertCacheMiss(t, ctx, cachedKR, spy, encDEK, aad)
	})

	t.Run("fanout_barrier_single_winner_all_losers_conflict", func(t *testing.T) {
		const n = 10
		base, err := local.NewWrapper("kek-1", makeSystemKey(84))
		if err != nil {
			t.Fatal(err)
		}
		plainKR, err := kek.NewKeyring("kek-1", base)
		if err != nil {
			t.Fatal(err)
		}
		plainStore := postgres.NewStore(envelope.New(plainKR, aesgcm.New()), postgres.Config{})
		if _, err := plainStore.CreateKey(ctx, db, "race-rot", "fanout"); err != nil {
			t.Fatalf("CreateKey: %v", err)
		}

		barrier := newBarrierWrapper(base, n)
		barrierKR, err := kek.NewKeyring("kek-1", barrier)
		if err != nil {
			t.Fatal(err)
		}
		store := postgres.NewStore(envelope.New(barrierKR, aesgcm.New()), postgres.Config{})

		var wg sync.WaitGroup
		var wins, conflicts, other atomic.Int32
		errs := make([]error, n)
		for i := 0; i < n; i++ {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				k, rotateErr := store.RotateKey(ctx, db, "race-rot", "fanout")
				errs[idx] = rotateErr
				switch {
				case rotateErr == nil && k.KeyVersion == 2:
					wins.Add(1)
				case errors.Is(rotateErr, encryption.ErrKeyConflict):
					conflicts.Add(1)
				default:
					other.Add(1)
				}
			}(i)
		}
		wg.Wait()

		if wins.Load() != 1 || conflicts.Load() != n-1 || other.Load() != 0 {
			t.Fatalf("outcomes = (wins:%d, conflicts:%d, other:%d), want (1, %d, 0); errs=%v",
				wins.Load(), conflicts.Load(), other.Load(), n-1, errs)
		}

		active, err := plainStore.GetActiveKey(ctx, db, "race-rot", "fanout")
		if err != nil {
			t.Fatalf("GetActiveKey: %v", err)
		}
		if active.KeyVersion != 2 {
			t.Fatalf("active KeyVersion = %d, want 2", active.KeyVersion)
		}
	})
}

func TestRotateKey_ConcurrentRewrap_ReturnsConflict(t *testing.T) {
	db := setupPostgres(t)
	ctx := context.Background()

	oldKey := makeSystemKey(85)
	newKey := makeSystemKey(185)
	oldBase, err := local.NewWrapper("kek-old", oldKey)
	if err != nil {
		t.Fatal(err)
	}
	spy := newRecordingGatingWrapper(oldBase)
	gatedKR, err := kek.NewKeyring("kek-old", spy)
	if err != nil {
		t.Fatal(err)
	}
	cachedKR, err := kek.NewCachingKeyring(gatedKR, kek.CacheConfig{TTL: time.Minute, MaxEntries: 64})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cachedKR.Close)

	rewrapKR, err := local.NewKeyringFromMap(map[string][]byte{
		"kek-old": oldKey,
		"kek-new": newKey,
	}, "kek-new")
	if err != nil {
		t.Fatal(err)
	}
	c := aesgcm.New()
	gatedStore := postgres.NewStore(envelope.New(cachedKR, c), postgres.Config{})
	rewrapEnv := envelope.New(rewrapKR, c)

	if _, err := gatedStore.CreateKey(ctx, db, "race-rewrap", "s-1"); err != nil {
		t.Fatalf("CreateKey: %v", err)
	}

	spy.resetGate()
	done := make(chan error, 1)
	go func() {
		_, rotateErr := gatedStore.RotateKey(ctx, db, "race-rewrap", "s-1")
		done <- rotateErr
	}()

	select {
	case <-spy.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("RotateKey never entered Wrap")
	}

	res, err := postgres.RewrapKeys(ctx, db, postgres.Config{}, rewrapEnv, postgres.RewrapKeysOptions{
		FromKEKID: "kek-old",
		ToKEKID:   "kek-new",
	})
	if err != nil {
		close(spy.release)
		t.Fatalf("RewrapKeys: %v", err)
	}
	if res.RewrappedRows != 1 {
		close(spy.release)
		t.Fatalf("RewrappedRows = %d, want 1", res.RewrappedRows)
	}

	spy.armed.Store(false)
	close(spy.release)

	if err := <-done; !errors.Is(err, encryption.ErrKeyConflict) {
		t.Fatalf("RotateKey after concurrent RewrapKeys: err = %v, want ErrKeyConflict", err)
	}

	active, err := gatedStore.GetActiveKey(ctx, db, "race-rewrap", "s-1")
	if err != nil {
		t.Fatalf("GetActiveKey: %v", err)
	}
	if active.KeyVersion != 1 || active.KEKID != "kek-new" || active.RevokedAt != nil {
		t.Fatalf("active key = (version:%d, kek:%s, revoked:%v), want (1, kek-new, nil)",
			active.KeyVersion, active.KEKID, active.RevokedAt)
	}

	encDEK, aad := spy.lastWrap()
	assertCacheMiss(t, ctx, cachedKR, spy, encDEK, aad)
}
