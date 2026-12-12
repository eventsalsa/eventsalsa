---
name: eventsalsa-security
description: Configure PII envelope encryption, GDPR crypto-shredding, AWS/GCP KMS wrappers, and HMAC blind indexing with eventsalsa/encryption.
---

# Security, Crypto-Shredding & PII Encryption

Protect personal data in immutable event logs while preserving deterministic lookups and GDPR erasure.

## 1. Crypto-Shredding via Subject Key Ring

In immutable append-only event streams, rows are never deleted on erasure. Instead:

1. Mark sensitive fields `@pii` in `.choreo` specs and declare `crypto_shred <subject_field>` on the aggregate (enforced by `choreo lint` rule `CHOREO101`).
2. Wrap codecs inside `internal/<module>/infra/persistence/` with `eventsalsa.dev/encryption/envelope` (`encryption/postgres` keystore + AAD scope binding to `stream_id` and `event_type`).
3. Store the wrapping KEK in production using `eventsalsa.dev/encryption/kek/awskms` or `eventsalsa.dev/encryption/kek/gcpkms` (`kek/local` for development/tests only).
4. Erase a subject's PII cleanly by destroying their subject DEK in the keystore, making historical encrypted fields permanently unreadable without mutating event streams.

## 2. Searchable Blind Indexes

- Mark searchable sensitive fields `@blind_index` in `.choreo`.
- Compute deterministic salted HMAC tokens via `eventsalsa.dev/encryption/hash` when projecting read models, so queries match indexed tokens without ever indexing plaintext PII.

## 3. Secrets & Transport Hygiene

- Never log decrypted payloads, raw tokens, or DEKs in `ObservabilityMiddleware` or integration trace metadata.
- Run `gosec ./...` and `govulncheck ./...` across all Go modules before opening or merging changes.
