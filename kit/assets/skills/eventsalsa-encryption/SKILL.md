---
name: eventsalsa-encryption
description: "Interpret @encrypt(erasable|rotatable [, by: <field>]) annotations into subject-scoped crypto-shredding, rotatable DEKs, encrypted snapshots, HMAC blind indexes, and stateless transit sealing."
---

# Envelope Encryption, Crypto-Shredding & Blind Indexes (`eventsalsa-encryption`)

Interprets tactical `@encrypt(erasable|rotatable [, by: <field>])` sensitivity annotations (`eventsalsa.dev/encryption`). Keep `<ctx>/domain` strictly on plaintext types with zero encryption/KMS imports; document KMS/KEK providers, scopes, cache TTLs, rotation cadences, and blind-index secrets inside `specs/**/infra.md`.

## 1. DEK Lifecycles

- **`erasable` (subject-scoped crypto-shredding):**
  - Create the subject DEK (`CreateKey`) **only** during primary subject creation (ensure the keystore schema exists and apply both `001_encryption_keys.sql` and `002_encryption_keys_tombstones.sql`, or combined `migrate-gen` output).
  - On updates, secondary-aggregate writes (`by: <field>`), and codec encodes, load the key exclusively with `GetActiveKey`—**never** fall back to `CreateKey` on `ErrKeyNotFound`, or erased keys get resurrected. Because `GetKey` and `GetActiveKey` return `ErrKeyNotFound` (never `ErrKeyDestroyed`) for tombstoned scopes, call `IsDestroyed` to distinguish erased subjects from unexpected missing keys without querying internal tombstone tables directly.
  - On reads/replays, map `ErrKeyNotFound` to a redacted zero value so historical streams remain replayable.
  - On erasure, run `DestroyKeys` (records a permanent tombstone and deletes DEKs), `snapshot.Store.Delete` (for every snapshot stream carrying that subject), and live/blind-index scrubbing **inside the same write transaction** using opaque subject IDs; call `CachingKeyring.Invalidate()` **strictly post-commit** and bound `kek.CacheConfig.TTL` within the erasure SLA across replicas (invalidation is process-local). Serialize concurrent lifecycle writes against erasure inside the write transaction (`SELECT ... FOR UPDATE` or equivalent status/DB guard).
- **`rotatable` (versioned DEK & batch KEK rotation):**
  - Rotate DEKs with `RotateKey`, store `KeyVersion` alongside ciphertext, and decode version-pinned via `GetKey`. Fail fast on `ErrKeyNotFound` (never zero-redact `rotatable` fields).
  - Rotate outer KEKs across rows in short batches via `postgres.RewrapKeys`, keeping historical KEKs mounted during rollout. Use `DeleteKeys` (no tombstone) only when deleting reusable operational scopes.
  - Classify `ErrKeyConflict` / concurrent initial `ErrKeyExists` as retryable OCC conflicts; treat `ErrKeyDestroyed` as a permanent rejection (never retry).

## 2. Batch Codecs, Snapshots & Blind Indexes

- **Event-Sourced codecs (`eventmap-gen -custom`):** Pass all encrypted fields in one comma-separated `-custom` flag alongside `-upcast` so decryption runs **before** schema upcasting. Use an explicit `DBTX` and a per-batch stack-scoped `SessionCache` wrapping `env.OpenSession(ctx, key)` with `defer session.Close()` so plaintext DEKs are zeroed on return. Keep non-PII projections on filtered/redacted decoders so erased subjects never break unrelated rebuilds or trigger KMS calls.
- **Snapshots:** Always order transformers **`[Gzip, encrypt]`** (compress plaintext first, never ciphertext). Use a single-subject `PayloadTransformer` when the whole snapshot shares one subject (`meta.StreamID`); use a per-field `snapshot.Codec[T]` wire DTO when a snapshot mixes non-PII and encrypted fields or multiple subjects/lifecycles.
- **Blind indexes (`eventsalsa.dev/encryption/hash`):** Key `HMACHasher` with a dedicated secret distinct from DEKs/KEKs, canonicalize inputs before hashing, define `*_bidx` as nullable `UNIQUE` (or partial `UNIQUE WHERE *_bidx IS NOT NULL`), write SQL `NULL` (never `HMAC("")`) on empty or redacted values, and scrub `*_bidx = NULL` on erasure. Batch/memoize key lookups across list queries with the same stack-scoped session cache.
- **State-Based repositories:** Encrypt fields directly in the repository layer inside `pgx.BeginFunc` (skip unused `eventmap-gen` files) and scrub live columns + `*_bidx` atomically on erasure.

## 3. Transit Sealing & Runtime Confidentiality Guardrail

- **Scoped rotatable KEK pool (default):** Prefer a small pool of rotatable KEKs scoped by trust boundary over one global KEK or per-BC asymmetric meshes (reserve asymmetric wrapping for zero-trust cross-org boundaries).
- **Wire pattern:** Use whole-payload stateful sealing (`entity`/`bucket`) for intra-BC queued messages (`eventsalsa-messaging`). For cross-BC Protobuf contracts, group sensitive fields into a stateless `SealedPayload` sub-message (`algorithm`, `kek_id`, `wrapped_dek`, `ciphertext` — omitting `nonce` and `aad`), validate `algorithm` against an allowlist, and **recompute AAD** independently from stable logical identity (excluding physical topic names) via `envelope.Seal` / `envelope.Open`. Cross-check canonical routing headers (`type`, `bc`, `event_id`) against the decoded contract before trusting them for AAD or dispatch, rejecting mismatches and missing/invalid encryption metadata fail-closed. Keep the outer message at `MetaEncryption: none` when the contract carries its own sealed payload. Because stateless transit DEKs cannot be crypto-shredded after delivery (`@encrypt(erasable)` on contracts), prefer omitting PII, claim-check references, or explicit cross-BC erasure fan-out.
- **Runtime confidentiality guardrail (all persistence styles):** Static codec checks prove only slot wiring—not real confidentiality. Application-layer envelope encryption complements (does not replace) transport-layer TLS/mTLS and PostgreSQL `sslmode`. Integration/E2E suites and Oracle probes must inject plaintext sentinel canaries for `@encrypt(...)` fields and assert zero plaintext canary bytes appear in database tables, snapshots, outbox/broker payloads, or logs.
- **Reference example:** Read [`references/encryption.md`](references/encryption.md) for verified `SessionCache`, `erasable` encode/decode + `CustomCodecs` wiring, `[Gzip, encrypt]`, `HMACHasher`, erasure, and `SealedPayload` snippets.
