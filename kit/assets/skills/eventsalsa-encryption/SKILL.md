---
name: eventsalsa-encryption
description: Implement subject-scoped erasable crypto-shredding, rotatable envelope encryption, eventmap-gen -custom field codecs, encrypted snapshots, and HMAC blind indexes cleanly.
---

# Envelope Encryption, Crypto-Shredding & Blind Indexes (`eventsalsa/encryption`)

Applies when domain events, aggregate state, snapshots, outbox payloads, or read models contain sensitive or personal data protected by envelope encryption (`eventsalsa.dev/encryption`). Per `eventsalsa-boundaries`, keep `FieldCodec`, `SessionCache`, and `HMACHasher` helpers inside `<ctx>/infra/persistence/` when only DB/event/snapshot codecs use them, or extract `<ctx>/infra/crypto/` only when shared with `gateways/` or `messaging/` (for example sealing outbox rows).

## 1. Tactical Definition (`.choreo` & `domain.md`) vs. `infra.md`

- **`.choreo` sensitivity annotation (`@encrypt`):** Mark sensitive `event` fields with `@encrypt(erasable[, by: <field>])` for subject-scoped crypto-shredding (GDPR right to erasure) or `@encrypt(rotatable[, by: <field>])` for long-lived confidential fields requiring periodic DEK rotation without erasure.
  - Omit `by: <field>` when the aggregate stream ID itself identifies the key subject.
  - Specify `by: <field>` when an event belongs to a secondary aggregate or cross-aggregate flow whose encrypting key belongs to another entity or tenant (for example `customer_email: string @encrypt(erasable, by: customer_id)` or `tax_id: string @encrypt(rotatable, by: tenant_id)`).
  - Only `@encrypt(erasable|rotatable [, by: <field>])` is supported in `.choreo`; blind indexes and key configuration belong in `infra.md`.
- **Pure `<ctx>/domain`:** Keep `<ctx>/domain` structs, `Decide`, `Evolve`, pure policies, and `spectest` cases operating strictly on plaintext domain types (`string`, etc.) with zero imports from `eventsalsa.dev/encryption`, `pgx`, or KMS SDKs.
- **`domain.md` vs. `infra.md`:** Document data-sensitivity invariants, erasure commands/events, and post-erasure domain behavior as plain numbered rules in `specs/<ctx>/domain.md`. Declare infrastructure choices—KMS/KEK provider (`kek/awskms`, `kek/gcpkms`, `kek/local`), KEK IDs, `encryption/postgres` schema/table overrides, DEK `scope` naming, `kek.CachingKeyring` TTL/capacity bounds, KEK rotation cadence, exact-match blind-index columns and dedicated HMAC secret sourcing, and snapshot retention—inside `specs/infra.md` or `specs/<ctx>/infra.md`.

## 2. DEK Lifecycles (`eventsalsa.dev/encryption/postgres`)

- **`@encrypt(erasable[, by: <field>])` — Subject-scoped non-rotatable DEK:**
  - **Creation (`Store.CreateKey`):** Create the subject's `key_version = 1` DEK **only** in the primary subject creation flow via `keyStore.CreateKey(ctx, tx, scope, subjectID)`.
  - **Updates, secondary aggregates & `FieldCodec.Encode` (`Store.GetActiveKey`):** On updates, `by: <field>` secondary-aggregate writes, and `FieldCodec.Encode`, load the DEK **only** via `keyStore.GetActiveKey(ctx, dbtx, scope, subjectID)`—**never** call `CreateKey` (including with an `ErrKeyExists` fallback) when `GetActiveKey` returns `encryption.ErrKeyNotFound`, because doing so would resurrect a destroyed DEK on post-erasure writes. Ensure `encryption/postgres/migrations/002_encryption_keys_tombstones.sql` (or combined `migrate-gen` output) is applied: `postgres.Store.DestroyKeys` writes a native erasure tombstone in `<schema>.<table>_tombstones`, so subsequent `CreateKey` and `RotateKey` calls return `encryption.ErrKeyDestroyed` (even if `DestroyKeys` ran on an empty scope). On secondary-aggregate writes that must fail fast without querying the internal tombstone table directly, check `keyStore.IsDestroyed(ctx, conn, scope, subjectID)` (observes uncommitted tombstones when `conn` is a `pgx.Tx`; returns `(false, nil)` for active, missing, or `DeleteKeys`-deleted scopes, and `(true, nil)` after `DestroyKeys`). Reject writes on `ErrKeyNotFound` and map `errors.Is(err, encryption.ErrKeyDestroyed)` to an explicit client error (e.g., `409 Conflict` / `410 Gone`)—never retry or fall back to key creation.
  - **Redacted zero decode on `ErrKeyNotFound`:** On reads and stream replays of `@encrypt(erasable)` fields, map `encryption.ErrKeyNotFound` to the redacted zero value (e.g., `""` or zero `V`) so crypto-shredded subjects leave historical streams and catch-up projections replayable.
  - **Erasure & post-commit cache invalidation:** Execute `keyStore.DestroyKeys(ctx, tx, scope, subjectID)` (which idempotently records the erasure tombstone—preserving `destroyed_at` on repeat calls—and hard-deletes all DEK rows for the scope) alongside `snapshotStore.Delete(ctx, tx, streamType, streamID)` (for every snapshot stream carrying that subject's state) inside an inline `cqrspostgres.Projection` (or `cqrspostgres.BatchProjection`) in the same write `pgx.Tx` as the erasure event. Always use opaque identifiers (not raw PII like emails or phone numbers) as `scope_id`. Call `cachingKeyring.Invalidate()` **strictly post-commit** (never only pre-commit while `tx` can still roll back), and size `kek.CacheConfig.TTL` within erasure SLA bounds across multi-replica deployments.
- **`@encrypt(rotatable[, by: <field>])` — Versioned DEK & batch KEK rotation:**
  - **Creation & DEK rotation:** Create `key_version = 1` via `keyStore.CreateKey(ctx, tx, scope, scopeID)` and rotate DEKs via `keyStore.RotateKey(ctx, tx, scope, scopeID)` (atomically revoking the prior active version and inserting `current_version + 1`).
  - **Version-pinned writes & reads:** On encode, read `keyStore.GetActiveKey(ctx, dbtx, scope, scopeID)` and persist `key.KeyVersion` alongside the field ciphertext; on decode, call `keyStore.GetKey(ctx, dbtx, scope, scopeID, keyVersion)` with the stored `keyVersion`.
  - **Fail-fast on `ErrKeyNotFound`:** Never redact or zero-decode `@encrypt(rotatable)` fields when `GetKey` or `GetActiveKey` returns `encryption.ErrKeyNotFound`; return the error immediately.
  - **Batch KEK rotation (`postgres.RewrapKeys`):** Rotate outer KEKs across stored DEKs via `postgres.RewrapKeys(ctx, pool, cfg, env, postgres.RewrapKeysOptions{FromKEKID: ..., ToKEKID: ..., BatchSize: ...})` in short `FOR UPDATE SKIP LOCKED` batch transactions while keeping historical KEK wrappers mounted in `kek.NewKeyring` during rollout. When removing a rotatable/operational scope that may be provisioned again later, use `keyStore.DeleteKeys` (no tombstone) rather than `DestroyKeys` (permanent tombstone).

## 3. Event-Sourced Codec Wiring (`eventmap-gen -custom`)

1. **Generate custom field codecs (`eventmap-gen -custom`):** Pass `-custom Event.Field,Event.vN.Field` as one comma-separated flag covering every `@encrypt(...)` event field (Go's `flag` parser overwrites repeated `-custom` flags; enforced against `.choreo` by `eventsalsa check-events` `EVENT006`). `eventmap-gen` generates `FieldCodec[D, E, V]`, `CustomCodecs[D]`, `NewCodec[D]`, `(*Codec[D]).Encode`, `(*Codec[D]).Decode`, and `DecodeAs[T, D]`; use `Codec[D]`/`DecodeAs` for customized events because `ToESEvents`, `FromESEvent`, `FromESEvents`, and `FromESEventAs` fail closed on them.
2. **Explicit `DBTX` & stack-scoped `SessionCache`:** Define an infrastructure dependency struct `D` carrying an explicit `DBTX` (`pgx.Tx` inside `InTx`/`InReadTx` or `*pgxpool.Pool` on standalone read paths, matching an adapter `DBTX` interface) plus an adapter-defined **stack-scoped session cache** (`SessionCache`) created per batch `EventCodec` call with `defer sessions.Close()` (calling `Session.Close()` on every opened `*envelope.Session`). Never store plaintext DEKs or sessions in globals or resolve transactions from `context.Context`.
3. **Keyring caching & batch `Envelope.OpenSession`:** Wrap the KMS or local `kek.Keyring` with `kek.NewCachingKeyring`, construct `env := envelope.New(cachingKeyring, aesgcm.New())`, and inside each batch `EventCodec` call open at most one `*envelope.Session` per `(scope, scopeID, keyVersion)` via `env.OpenSession(ctx, key)` cached on the local `SessionCache` so `defer sessions.Close()` scrubs all plaintext DEKs via `encryption.ZeroBytes` before returning.
4. **Decrypt-before-upcast:** Decrypt each versioned struct field (`v1`, `v2`, ...) inside `FieldCodec[D, E, V]` during unmarshaling **before** running `v1 -> vN` schema upcasters, keeping historical ciphertext formats decoupled from newer domain shapes.
5. **Skip decoding in non-PII projections:** Projections and consumer handlers that do not read encrypted fields must filter early (`consumer.OnEventTypes` / `switch pe.EventType`) or use non-decrypting projections/codecs so non-PII workflows never query `encryption_keys` or invoke KMS unwraps.

## 4. Snapshots (`eventsalsa/snapshot`)

- **Explicit `(ctx, tx, meta)` with `[Gzip, encrypt]`:** Snapshot `PayloadTransformer`s accept explicit `(ctx, tx, meta)` so a custom envelope-encrypting transformer built with `snapshot.FuncTransformer` resolves the subject DEK on `tx` from `meta` without `context.Context` transaction lookups. Always order `Transformers` as **`[snapshot.Gzip(), <encryptTransformer>]`** (compress plaintext first, then encrypt ciphertext; never compress encrypted bytes).
- **Single-subject `PayloadTransformer` vs. mixed/cross-subject `Codec[T]` wire DTOs:**
  - Use `[snapshot.Gzip(), <encryptTransformer>]` when an entire aggregate snapshot belongs to one encryption subject (`meta.StreamID`).
  - When an aggregate snapshot holds mixed non-PII and encrypted state—or spans multiple subjects (`by: <field>`) or both `erasable` and `rotatable` keys—keep `Transformers` free of a single subject DEK and implement a `snapshot.Codec[T]` using wire DTOs with per-field ciphertext and key scope/version metadata so each field decrypts or zero-redacts independently.
- **Erasure cleanup & avoiding generic hook wrappers:** Keep `cqrspostgres.NewSnapshotAdapter` for normal commands, and use a single explicit `cqrspostgres.InTx` with `LoadTx` / `AppendTx` for the few lifecycle handlers that need extra in-tx SQL (`keyStore.CreateKey` on creation, `keyStore.IsDestroyed` before deciding, or `keyStore.DestroyKeys` + `snapshotStore.Delete` on erasure) — calling `cachingKeyring.Invalidate()` right after `InTx` returns `nil`. Because erasure handlers do not go through `NewSnapshotAdapter`, they commit atomically in one transaction without re-writing a snapshot immediately after deleting it, and avoid generic per-context hook wrappers around `EventRepository` and `snapshot.Repository`.

## 5. State-Based Repositories (`persistence.NewAdapter` + `pgx.BeginFunc`)

- **Explicit `pgx.Tx` composition:** Build encrypted State-Based repositories with `persistence.NewAdapter` wrapping `pgx.BeginFunc` so reading state, calling `CreateKey`/`GetActiveKey`, writing ciphertext and `*_bidx` columns, inserting outbox messages, and version-checked updates (`WHERE version = $N`) commit atomically in one `tx`.
- **Minimize then seal sensitive outbox payloads:** Prefer omitting sensitive PII from published integration contracts and SQL outbox rows entirely; whenever an outbound command or contract must carry sensitive data, apply whole-payload envelope encryption (`entity` subject DEK or `bucket` daily outbox DEK) using `messaging.BuildAAD(msg.UUID, msgType, bc)` before inserting into `outbox_messages` inside the same `tx` rather than storing plaintext PII in durable outbox tables or DLQs. See `eventsalsa-watermill` for router middleware ordering (`PoisonQueueWithFilter` outside `Decrypt`) and `ErrKeyDestroyed` skip semantics.
- **Scrub live rows atomically on erasure:** Inside a single `tx`, scrub live ciphertext columns (to `NULL` or redacted sentinel) and set all `*_bidx` columns to `NULL` across live state and read-model tables alongside `keyStore.DestroyKeys(ctx, tx, scope, subjectID)`; then call `cachingKeyring.Invalidate()` post-commit.

## 6. Read Models, Blind Indexes & `query.Bus`

- **Exact-match blind indexes (`eventsalsa.dev/encryption/hash`):**
  - When encrypted read models or state tables require exact-match equality lookup, store a deterministic digest in a `*_bidx` column computed via `hash.NewHMACHasher(hmacKey)` (`hash.HMACHasher`).
  - Key `HMACHasher` with a **dedicated HMAC secret** distinct from DEKs and KEKs (configured and documented in `infra.md`).
  - **Canonicalize inputs before hashing** (for example `strings.TrimSpace` + `strings.ToLower` for emails) so equivalent lookup inputs produce identical digests.
  - Define `*_bidx` as a **nullable `UNIQUE`** column (or `UNIQUE` partial index `WHERE *_bidx IS NOT NULL`) and **write SQL `NULL` (never `HMAC("")`) on empty or redacted values** so absent or erased values never collide on `HMAC("")`.
  - **Scrub `*_bidx = NULL`** alongside ciphertext columns on erasure so deleted subjects cannot be correlated via dictionary probes.
- **Batch/memoize `GetKey` in `query.Bus` list queries:** Wrap list/search reads in a read transaction (`InReadTx` / `pgx.ReadOnly`), memoize or batch-fetch `Store.GetKey` / `Store.GetActiveKey` per distinct `(scope, scopeID, keyVersion)` across result rows, and reuse the stack-scoped `SessionCache` pattern from §3 (`defer sessions.Close()`) to avoid N+1 DB lookups and KMS unwraps. Apply the §2 `ErrKeyNotFound` rules (zero-redact `erasable`; fail fast on `rotatable`).

## 7. Encryption in Transit (Cross-BC Contracts & Outbox Boundary)

Application-layer envelope encryption protects payloads inside brokers, SQL outboxes, and DLQs; it complements (does not replace) transport-layer security such as TLS/mTLS and PostgreSQL `sslmode`.

- **Scoped rotatable KEK pool (default):** Prefer a small pool of rotatable KEKs scoped by trust boundary (for example, per producer BC, domain, or sensitivity tier) rather than one global system KEK or a mesh of per-BC asymmetric keypairs. With KMS IAM, grant producers `Wrap`/`Encrypt` and only authorized consumer BCs `Unwrap`/`Decrypt`, preserving 1:N pub/sub decoupling while limiting blast radius and keeping rotation straightforward via `kek.Keyring` (keep historical KEKs mounted while in-flight messages and DLQs drain). Reserve per-BC asymmetric keypairs (X25519/HPKE or RSA-OAEP with multi-recipient DEK wrapping) for zero-trust or cross-org boundaries that cannot share a KMS or trust boundary; remember asymmetric encryption alone does not authenticate the sender.
- **Choose the right wire pattern for the boundary:**
  - **Intra-BC queued messages (`outbox_messages`, internal topics):** Use whole-payload stateful encryption (`entity` or `bucket` scope) with `eventsalsa.dev/cqrs/messaging` headers and `messaging.BuildAAD`, since internal commands and events are often non-Proto and share one trust boundary.
  - **Cross-BC Proto integration contracts:** Keep routing IDs and non-PII fields readable by using field-level or grouped sub-message **stateless** envelope encryption terminated at Producer and Inbound ACLs. Grouping a contract's sensitive fields into one sub-message pays a single KMS wrap/unwrap per message instead of one per field, and leaves broker routing, metrics, and non-PII subscribers free of KMS calls. Keep the outer Watermill message at `MetaEncryption: none` when the Proto contract carries its own sealed payload; reserve `MetaEncryption: transit` for whole-payload stateless relays.
- **Recommended `SealedPayload` Proto shape:**

  ```protobuf
  message SealedPayload {
    string algorithm = 1;  // e.g. "aes-256-gcm"; receiver checks allowlist before decrypting
    string kek_id = 2;     // KEK identifier used to wrap wrapped_dek
    bytes wrapped_dek = 3; // stateless DEK wrapped by kek_id (bound to recomputed AAD)
    bytes ciphertext = 4;  // self-contained AEAD output: [nonce][ciphertext][tag]
  }
  ```

  - **Omit `nonce`:** `cipher.Cipher` (such as `cipher/aesgcm`) already packs `[nonce][ciphertext][tag]` inside `ciphertext`; duplicating it creates mismatch bugs and ties the schema to one nonce layout.
  - **Omit `aad`:** Receivers must independently recompute expected AAD from stable outer contract identity (for example `messaging.BuildAAD(eventID, contractType, producerBC)` — excluding transport topic names so forwarding and DLQs stay decryptable). Reading `aad` out of the sealed payload itself would let a transplanted blob pass verification trivially.
  - **Validate `algorithm`:** Check `algorithm` against an explicit allowlist on the receiver before decrypting so future cipher migrations remain explicit and safe against downgrade or confusion bugs.
- **Stateless Go helper (`envelope.Seal` / `envelope.Open`):** Use `env.Seal(ctx, plaintext, aad)` and `env.Open(ctx, blob, aad)` with `envelope.SealedBlob{KEKID, WrappedDEK, Ciphertext}` so no `KeyScope` or `encryption_keys` row is required. Both methods bind `aad` to the KEK wrap/unwrap *and* the payload AEAD, validate non-empty fields before calling KMS, and scrub ephemeral plaintext DEKs via `encryption.ZeroBytes`.
- **Handling `CHOREO105` (`@encrypt(erasable)` on contracts):** Because stateless transit DEKs cannot be crypto-shredded after delivery, prefer (1) omitting or minimizing PII on integration contracts, (2) passing a claim-check / reference ID fetched from an authorized API, or (3) implementing explicit cross-BC erasure fan-out when downstream contexts must persist erasable data.
