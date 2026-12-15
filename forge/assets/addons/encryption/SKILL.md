---
name: eventsalsa-encryption
addon: encryption
summary: Envelope DEKs, subject crypto-shredding vs. rotatable secrets, AAD upcasting, KMS, and blind indexes
description: Protect PII and operational secrets in immutable event streams with eventsalsa/encryption, KMS, key lifecycles, and blind indexes.
---

# Encryption, Key Lifecycles & Blind Indexes (`eventsalsa/encryption`)

Applies when persisting regulated PII or sensitive operational credentials in append-only event streams or read models.

1. **Subject-scoped PII vs. rotatable secrets:**
   - **Identity/subject-scoped PII (non-rotatable DEK):** Bind one DEK per `(scope, subjectID)` (for example, `"user_pii"` + `userID`) and reuse it rather than rotating on routine writes. For GDPR Article 17 erasure, hard-delete via `Store.DestroyKeys` in the deletion tx (`RevokeKeys` only soft-revokes and keeps historical payloads decryptable) and call `cachedKeyring.Invalidate()` when using `kek.CachingKeyring` (`GetActiveKey`/`GetKey` then return `encryption.ErrKeyNotFound`).
   - **Rotatable credentials (API keys, OAuth/webhook secrets):** Rotate periodically via `Store.RotateKey` (atomically soft-revokes prior version and advances `KeyVersion`) and decrypt historical audit records via explicit `Store.GetKey(..., version)`.
   - **Master KEK rotation:** Batch-rewrap stored DEKs in place via `postgres.RewrapKeys`.
2. **Envelope DEKs, KMS & schema setup:** Ensure an earlier migration creates the target schema before `encryption/postgres/migrations` (which omits `CREATE SCHEMA`). Use `envelope.Envelope.OpenSession` (`defer session.Close()` zeroes DEK memory) with canonical `KeyScope` AAD, backed by `kek/awskms` or `kek/gcpkms` (`kek/local` dev/test only), optionally wrapped with `kek.NewCachingKeyring`.
3. **AAD upcasting & narrow-tx pool wiring:** Always decrypt ciphertexts using persisted `pe.EventVersion` **before** upcasting `v1 -> vN` in memory. Because `encryption/postgres.NewStore` is stateless and narrow-tx `EventCodec.Encode` runs before `InTx`, pass `*pgxpool.Pool` into `Store` methods (`TxFromContext` works under wide `MustTxMiddleware` or inside a deletion tx).
4. **Encrypted projections & blind indexes:** Never project cleartext PII—persist ciphertext + `key_version` alongside exact-match `hash.NewHMACHasher(key).Hash(...)` blind indexes using a dedicated HMAC key separate from KEKs. Keep encryption boundaries in Go adapters and `.proto` contracts (`@pii`/`@blind_index`/`crypto_shred` were removed from `.choreo`; unified `@encrypt` is tracked in issue `#149`).
