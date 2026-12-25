//go:build integration

package postgres_test

import (
	"context"
	"errors"
	"testing"

	"eventsalsa.dev/encryption"
	"eventsalsa.dev/encryption/cipher/aesgcm"
	"eventsalsa.dev/encryption/envelope"
	"eventsalsa.dev/encryption/kek/local"
	"eventsalsa.dev/encryption/postgres"
	"eventsalsa.dev/encryption/postgres/migrations"
)

func TestReservedSQLIdentifiers(t *testing.T) {
	db := setupPostgres(t)
	ctx := context.Background()

	cfg := postgres.Config{
		Schema: "order",
		Table:  "user",
	}

	if _, err := db.Exec(ctx, `CREATE SCHEMA IF NOT EXISTS "order"`); err != nil {
		t.Fatalf("create reserved schema: %v", err)
	}

	ddl, err := migrations.SQL(cfg)
	if err != nil {
		t.Fatalf("migrations.SQL: %v", err)
	}
	if _, err := db.Exec(ctx, ddl); err != nil {
		t.Fatalf("apply reserved migration: %v", err)
	}
	if _, err := db.Exec(ctx, ddl); err != nil {
		t.Fatalf("re-apply reserved migration: %v", err)
	}

	c := aesgcm.New()
	keyring, err := local.NewKeyringFromMap(map[string][]byte{
		"kek-1": makeSystemKey(1),
		"kek-2": makeSystemKey(2),
	}, "kek-1")
	if err != nil {
		t.Fatalf("NewKeyringFromMap: %v", err)
	}
	env := envelope.New(keyring, c)
	store := postgres.NewStore(env, cfg)

	v1, err := store.CreateKey(ctx, db, "tenant", "t-1")
	if err != nil {
		t.Fatalf("CreateKey: %v", err)
	}
	if v1.KeyVersion != 1 {
		t.Fatalf("CreateKey version = %d, want 1", v1.KeyVersion)
	}

	ct, err := env.EncryptString(ctx, v1, "payload", []byte("aad"))
	if err != nil {
		t.Fatalf("EncryptString: %v", err)
	}

	active, err := store.GetActiveKey(ctx, db, "tenant", "t-1")
	if err != nil {
		t.Fatalf("GetActiveKey: %v", err)
	}
	if active.KeyVersion != 1 {
		t.Fatalf("GetActiveKey version = %d, want 1", active.KeyVersion)
	}

	v2, err := store.RotateKey(ctx, db, "tenant", "t-1")
	if err != nil {
		t.Fatalf("RotateKey: %v", err)
	}
	if v2.KeyVersion != 2 {
		t.Fatalf("RotateKey version = %d, want 2", v2.KeyVersion)
	}

	version, err := store.ActiveKeyVersion(ctx, db, "tenant", "t-1")
	if err != nil {
		t.Fatalf("ActiveKeyVersion: %v", err)
	}
	if version != 2 {
		t.Fatalf("ActiveKeyVersion = %d, want 2", version)
	}

	gotV1, err := store.GetKey(ctx, db, "tenant", "t-1", 1)
	if err != nil {
		t.Fatalf("GetKey v1: %v", err)
	}
	if gotV1.RevokedAt == nil {
		t.Fatal("expected v1 to be revoked after rotation")
	}

	if err := store.RevokeKeys(ctx, db, "tenant", "t-1"); err != nil {
		t.Fatalf("RevokeKeys: %v", err)
	}

	destroyed, err := store.IsDestroyed(ctx, db, "tenant", "t-1")
	if err != nil {
		t.Fatalf("IsDestroyed: %v", err)
	}
	if destroyed {
		t.Fatal("expected IsDestroyed = false before DestroyKeys")
	}

	dryRun, err := postgres.RewrapKeys(ctx, db, cfg, env, postgres.RewrapKeysOptions{
		FromKEKID: "kek-1",
		ToKEKID:   "kek-2",
		DryRun:    true,
	})
	if err != nil {
		t.Fatalf("RewrapKeys dry run: %v", err)
	}
	if dryRun.MatchedRows != 2 || dryRun.RemainingRows != 2 {
		t.Fatalf("dry run = %+v, want MatchedRows=2 RemainingRows=2", dryRun)
	}

	rewrapped, err := postgres.RewrapKeys(ctx, db, cfg, env, postgres.RewrapKeysOptions{
		FromKEKID: "kek-1",
		ToKEKID:   "kek-2",
		BatchSize: 1,
	})
	if err != nil {
		t.Fatalf("RewrapKeys: %v", err)
	}
	if rewrapped.RewrappedRows != 2 || rewrapped.RemainingRows != 0 {
		t.Fatalf("rewrap = %+v, want RewrappedRows=2 RemainingRows=0", rewrapped)
	}

	rewrappedV1, err := store.GetKey(ctx, db, "tenant", "t-1", 1)
	if err != nil {
		t.Fatalf("GetKey v1 after rewrap: %v", err)
	}
	if rewrappedV1.KEKID != "kek-2" {
		t.Fatalf("v1 KEKID = %q, want kek-2", rewrappedV1.KEKID)
	}
	pt, err := env.DecryptString(ctx, rewrappedV1, ct, []byte("aad"))
	if err != nil {
		t.Fatalf("DecryptString after rewrap: %v", err)
	}
	if pt != "payload" {
		t.Fatalf("plaintext = %q, want payload", pt)
	}

	if err := store.DeleteKeys(ctx, db, "tenant", "t-1"); err != nil {
		t.Fatalf("DeleteKeys: %v", err)
	}
	destroyed, err = store.IsDestroyed(ctx, db, "tenant", "t-1")
	if err != nil {
		t.Fatalf("IsDestroyed after DeleteKeys: %v", err)
	}
	if destroyed {
		t.Fatal("expected IsDestroyed = false after DeleteKeys")
	}

	if _, err := store.CreateKey(ctx, db, "tenant", "t-1"); err != nil {
		t.Fatalf("CreateKey after DeleteKeys: %v", err)
	}

	if err := store.DestroyKeys(ctx, db, "tenant", "t-1"); err != nil {
		t.Fatalf("DestroyKeys: %v", err)
	}
	destroyed, err = store.IsDestroyed(ctx, db, "tenant", "t-1")
	if err != nil {
		t.Fatalf("IsDestroyed after DestroyKeys: %v", err)
	}
	if !destroyed {
		t.Fatal("expected IsDestroyed = true after DestroyKeys")
	}
	if _, err := store.CreateKey(ctx, db, "tenant", "t-1"); !errors.Is(err, encryption.ErrKeyDestroyed) {
		t.Fatalf("CreateKey after DestroyKeys: err = %v, want ErrKeyDestroyed", err)
	}

	var reservedTombstones, defaultTombstones int
	if err := db.QueryRow(ctx,
		`SELECT COUNT(*) FROM "order"."user_tombstones" WHERE scope = 'tenant' AND scope_id = 't-1'`,
	).Scan(&reservedTombstones); err != nil {
		t.Fatalf("count reserved tombstones: %v", err)
	}
	if err := db.QueryRow(ctx,
		`SELECT COUNT(*) FROM "infrastructure"."encryption_keys_tombstones" WHERE scope = 'tenant' AND scope_id = 't-1'`,
	).Scan(&defaultTombstones); err != nil {
		t.Fatalf("count default tombstones: %v", err)
	}
	if reservedTombstones != 1 || defaultTombstones != 0 {
		t.Fatalf("tombstone counts = (reserved:%d, default:%d), want (1, 0)", reservedTombstones, defaultTombstones)
	}
}
