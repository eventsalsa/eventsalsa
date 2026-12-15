---
name: eventsalsa-encryption
addon: encryption
summary: Envelope DEKs, GDPR crypto-shredding, versioned AAD upcasting, KMS, and HMAC blind indexes
description: Protect PII in immutable event streams with eventsalsa/encryption, crypto-shredding, KMS, and blind indexes.
---

# Encryption, Crypto-Shredding & Blind Indexes (`eventsalsa/encryption`)

Applies when persisting regulated PII inside append-only events or projections.

1. **Envelope DEKs & schema setup:** Ensure an earlier migration creates the target schema before `encryption/postgres/migrations` (which omits `CREATE SCHEMA`). Use `envelope.Envelope.OpenSession` (`defer session.Close()` zeroes DEK memory) with canonical `KeyScope` AAD, backed by `kek/awskms` or `kek/gcpkms` (`kek/local` dev/test only), optionally wrapped with `kek.NewCachingKeyring`.
2. **AAD upcasting & narrow-tx pool wiring:** Always decrypt ciphertexts using persisted `pe.EventVersion` **before** upcasting `v1 -> vN` in memory. Because `encryption/postgres.NewStore` is stateless and narrow-tx `EventCodec.Encode` runs before `InTx`, pass `*pgxpool.Pool` into `encryption/postgres.Store` methods (`TxFromContext` works under wide `MustTxMiddleware`).
3. **PII-safe projections & erasure:** Store ciphertexts + `key_version` alongside deterministic keyed `hash.NewHMACHasher(key).Hash(...)` blind-index columns in read models—never project cleartext PII. Call `Store.DestroyKeys` for GDPR erasure across DEK versions, `Store.RotateKey` (atomically revokes prior version and advances `key_version`) for rotation (`RevokeKeys` cleans up any older unrevoked rows), and `postgres.RewrapKeys` after KEK rotation.
