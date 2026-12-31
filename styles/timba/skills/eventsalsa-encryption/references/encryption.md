# Envelope Encryption, Crypto-Shredding & Transit Sealing Reference

## 1. Stack-Scoped `SessionCache` & Fail-Closed `erasable` Encode

Never call `CreateKey` inside `FieldCodec.Encode` or update paths for `@encrypt(erasable)` scopes—only primary subject creation creates the key.

```go
type keyRef struct {
	scope   string
	scopeID string
	version int
}

type SessionCache struct {
	env      *envelope.Envelope
	sessions map[keyRef]*envelope.Session
}

func NewSessionCache(env *envelope.Envelope) *SessionCache {
	return &SessionCache{env: env, sessions: make(map[keyRef]*envelope.Session)}
}

func (c *SessionCache) Open(ctx context.Context, key *encryption.EncryptedKey) (*envelope.Session, error) {
	ref := keyRef{scope: key.Scope, scopeID: key.ScopeID, version: key.KeyVersion}
	if s, ok := c.sessions[ref]; ok {
		return s, nil
	}
	s, err := c.env.OpenSession(ctx, key)
	if err != nil {
		return nil, err
	}
	c.sessions[ref] = s
	return s, nil
}

func (c *SessionCache) Close() {
	for ref, s := range c.sessions {
		s.Close() // scrubs plaintext DEK via encryption.ZeroBytes
		delete(c.sessions, ref)
	}
}
```

```go
// FieldCodec.Encode for @encrypt(erasable): fail closed on ErrKeyNotFound.
func encodeErasable(ctx context.Context, d Deps, scope, subjectID, plaintext string, aad []byte) ([]byte, error) {
	key, err := d.KeyStore.GetActiveKey(ctx, d.DBTX, scope, subjectID)
	if errors.Is(err, encryption.ErrKeyNotFound) {
		// GetActiveKey returns ErrKeyNotFound (never ErrKeyDestroyed) for tombstoned scopes.
		// Never fall back to CreateKey here; call IsDestroyed to classify erased subjects.
		return nil, err
	}
	if err != nil {
		return nil, err
	}
	sess, err := d.Sessions.Open(ctx, key)
	if err != nil {
		return nil, err
	}
	ct, err := sess.EncryptString(plaintext, aad)
	if err != nil {
		return nil, err
	}
	return json.Marshal(ct)
}

// FieldCodec.Decode for @encrypt(erasable): redact on ErrKeyNotFound so replays stay healthy.
// For @encrypt(rotatable), decode version-pinned via GetKey and fail fast on ErrKeyNotFound.
func decodeErasable(ctx context.Context, d Deps, scope, subjectID string, raw []byte, aad []byte) (string, error) {
	var ct string
	if err := json.Unmarshal(raw, &ct); err != nil {
		return "", err
	}
	key, err := d.KeyStore.GetActiveKey(ctx, d.DBTX, scope, subjectID)
	if errors.Is(err, encryption.ErrKeyNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	sess, err := d.Sessions.Open(ctx, key)
	if err != nil {
		return "", err
	}
	return sess.DecryptString(ct, aad)
}
```

Wire these helpers into `eventmap-gen`'s generated `CustomCodecs[D]` passed to `NewCodec[D](custom)` (or `NewCodec[D](custom, upcasters)` when `-upcast` is passed), and decode with `(*Codec[D]).Decode` / `DecodeAs[T, D]`; legacy `ToESEvents`, `FromESEvent`, `FromESEvents`, and `FromESEventAs` fail closed on customized events. Call `defer sessions.Close()` at the top of every batch `EventCodec` or list-query execution.

## 2. Compress-Before-Encrypt Snapshot Transformers

```go
gz, err := snapshot.Gzip()
if err != nil {
	return nil, err
}

encTF := snapshot.FuncTransformer(
	func(ctx context.Context, tx pgx.Tx, meta snapshot.PayloadMeta, plaintext []byte) ([]byte, error) {
		// Single-subject erasable scope; rotatable scopes store KeyVersion in metadata and use GetKey.
		key, err := keyStore.GetActiveKey(ctx, tx, "customer_pii", meta.StreamID)
		if err != nil {
			return nil, err
		}
		aad, err := messaging.BuildAAD(meta.StreamID, meta.StreamType, "ordering")
		if err != nil {
			return nil, err
		}
		return env.Encrypt(ctx, key, plaintext, aad)
	},
	func(ctx context.Context, tx pgx.Tx, meta snapshot.PayloadMeta, ciphertext []byte) ([]byte, error) {
		// ErrKeyNotFound falls back to full replay when FailOnCorruptSnapshot is false
		// (or aborts when FailOnCorruptSnapshot is true / matched by IsFatalError).
		key, err := keyStore.GetActiveKey(ctx, tx, "customer_pii", meta.StreamID)
		if err != nil {
			return nil, err
		}
		aad, err := messaging.BuildAAD(meta.StreamID, meta.StreamType, "ordering")
		if err != nil {
			return nil, err
		}
		return env.Decrypt(ctx, key, ciphertext, aad)
	},
)

transformers := []snapshot.PayloadTransformer{gz, encTF} // Always gzip BEFORE encrypt.
```

For snapshots mixing non-PII and encrypted fields (or spanning multiple subjects/lifecycles), leave `Transformers` free of a single subject DEK and implement `snapshot.Codec[T]` with per-field ciphertext DTOs.

## 3. Atomic Erasure & Post-Commit Cache Invalidation

```go
err := cqrspostgres.InTx(ctx, pool, func(txCtx context.Context, tx pgx.Tx) error {
	// Append erasure event, destroy DEKs (writes tombstone), delete snapshots, scrub *_bidx = NULL.
	if err := appendErasureEventTx(txCtx, tx, subjectID); err != nil {
		return err
	}
	if err := keyStore.DestroyKeys(txCtx, tx, "customer_pii", subjectID); err != nil {
		return err
	}
	if err := snapStore.Delete(txCtx, tx, "customer", subjectID); err != nil {
		return err
	}
	_, err := tx.Exec(txCtx, `
		UPDATE ordering.customer_email_claims SET email_bidx = NULL WHERE customer_id = $1
	`, subjectID)
	return err
})
if err == nil {
	cachingKeyring.Invalidate() // Strictly post-commit.
}
```

## 4. Canonicalized Nullable Blind Index (`HMACHasher`)

```go
func hashEmail(hasher *hash.HMACHasher, email string) *string {
	canon := strings.ToLower(strings.TrimSpace(email))
	if canon == "" {
		return nil // Store SQL NULL, never HMAC("").
	}
	digest := hasher.Hash(canon)
	return &digest
}
```

On write-side operational reservation/lookup tables (or state-based aggregate tables, never disposable projection views), pair with a nullable partial unique index: `CREATE UNIQUE INDEX ... ON ordering.customer_email_claims (email_bidx) WHERE email_bidx IS NOT NULL;`.

## 5. Stateless `SealedPayload` for `public/` `.proto` Contracts (`envelope.Seal` / `Open`)

Apply this pattern to any `public/` `.proto` contract (`commands`, `queries`, and `events`) that must carry `@encrypt(...)` fields—regardless of sync vs. broker transport (prefer omitting PII or claim-check opaque IDs on cross-BC `public/events`). Seal and open strictly at trusted boundary adapters (`delivery/` ↔ `command.Bus` / `query.Bus`, inbound/outbound ACLs).

```protobuf
message SealedPayload {
  string algorithm = 1;  // allowlisted on receiver, e.g. "aes-256-gcm"
  string kek_id = 2;
  bytes wrapped_dek = 3;
  bytes ciphertext = 4;  // AEAD output: [nonce][ciphertext][tag]
}
```

Serialize a named inner `.proto` message (rather than an anonymous JSON blob) per cohesive group sharing the same lifecycle, subject scope, consumer access boundary, and optionality. Split into separate `SealedPayload` fields whenever any of those differ (`erasable` vs. `rotatable`, distinct `by:` scopes, distinct consumer least-privilege needs, or independently optional/patched fields).

Omit `nonce` and `aad`: recompute `aad` independently from stable logical identity—command/query/event ID, contract type, and bounded context (e.g., `messaging.BuildAAD(eventID, contractType, producerBC)` for events, or command/query ID + contract type + owning BC for synchronous calls)—on both `env.Seal(ctx, plaintext, aad)` and `env.Open(ctx, blob, aad)`. Over brokers, cross-check canonical routing metadata (`eventsalsa_type`, `eventsalsa_bc`, `eventsalsa_event_id`) against the decoded contract before trusting it for AAD or dispatch, and reject missing/invalid `eventsalsa_encryption` headers or mismatches fail-closed. Because stateless transit DEKs cannot be crypto-shredded via `DestroyKeys`, record scrubbing/purge/retention limits or explicit cross-BC erasure fan-out in `specs/**/infra.md` whenever sealed `@encrypt(erasable)` payloads can be retained on brokers, outboxes, or DLQs.
