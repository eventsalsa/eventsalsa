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
	if err != nil {
		// Never fall back to CreateKey here; check IsDestroyed to classify 409/410.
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

Call `defer sessions.Close()` at the top of every batch `EventCodec` or list-query execution.

## 2. Compress-Before-Encrypt Snapshot Transformers

```go
gz, err := snapshot.Gzip()
if err != nil {
	return nil, err
}

encTF := snapshot.FuncTransformer(
	func(ctx context.Context, tx pgx.Tx, meta snapshot.PayloadMeta, plaintext []byte) ([]byte, error) {
		key, err := keyStore.GetActiveKey(ctx, tx, "patient_pii", meta.StreamID)
		if err != nil {
			return nil, err
		}
		aad, err := messaging.BuildAAD(meta.StreamID, meta.StreamType, "reception")
		if err != nil {
			return nil, err
		}
		return env.Encrypt(ctx, key, plaintext, aad)
	},
	func(ctx context.Context, tx pgx.Tx, meta snapshot.PayloadMeta, ciphertext []byte) ([]byte, error) {
		key, err := keyStore.GetActiveKey(ctx, tx, "patient_pii", meta.StreamID)
		if err != nil {
			return nil, err
		}
		aad, err := messaging.BuildAAD(meta.StreamID, meta.StreamType, "reception")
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
	if err := keyStore.DestroyKeys(txCtx, tx, "patient_pii", subjectID); err != nil {
		return err
	}
	if err := snapStore.Delete(txCtx, tx, "patient", subjectID); err != nil {
		return err
	}
	_, err := tx.Exec(txCtx, `
		UPDATE reception.patient_profiles SET email_bidx = NULL WHERE patient_id = $1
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

Pair with a nullable partial unique index: `CREATE UNIQUE INDEX ... ON ... (email_bidx) WHERE email_bidx IS NOT NULL;`.

## 5. Stateless Cross-BC `SealedPayload` (`envelope.Seal` / `Open`)

```protobuf
message SealedPayload {
  string algorithm = 1;  // allowlisted on receiver, e.g. "aes-256-gcm"
  string kek_id = 2;
  bytes wrapped_dek = 3;
  bytes ciphertext = 4;  // AEAD output: [nonce][ciphertext][tag]
}
```

Omit `nonce` and `aad`: recompute `aad` independently from logical identity (`messaging.BuildAAD(eventID, contractType, producerBC)`) on both `env.Seal(ctx, plaintext, aad)` and `env.Open(ctx, blob, aad)`.
