---
name: eventsalsa-security
description: Configure PII envelope encryption, GDPR crypto-shredding, AWS/GCP KMS wrappers, version-safe AAD upcasting, and HMAC blind indexing with eventsalsa/encryption.
---

# Security, Crypto-Shredding & PII Encryption

Protect personal data in immutable event logs while preserving deterministic lookups, schema upcasting, and GDPR erasure.

## 1. Crypto-Shredding via Subject Key Ring

In immutable append-only event streams, rows are never deleted on erasure. Instead:

1. Mark sensitive fields `@pii` in `.choreo` specs and declare `crypto_shred <subject_field>` on the aggregate (enforced by `choreo lint` rule `CHOREO101`).
2. Wrap codecs inside `internal/<module>/infra/persistence/` with `eventsalsa.dev/encryption/envelope` (`encryption/postgres` keystore + AAD scope binding `stream_type`, `stream_id`, `event_type`, and `event_version`).
3. **Version-safe AAD upcasting:** When upcasting an encrypted `v1` event to `v2`, always verify and decrypt using `pe.EventVersion` (the persisted version written in PostgreSQL) **before** upcasting the decrypted `v1` struct to `v2`.
4. Store the wrapping KEK in production using `eventsalsa.dev/encryption/kek/awskms` or `eventsalsa.dev/encryption/kek/gcpkms` (`kek/local` for development/tests only).
5. Erase a subject's PII cleanly via `encryption/postgres.Store.DestroyKeys` to revoke their subject DEK ring, making historical encrypted fields (both `v1` and `v2`) permanently unreadable without mutating event streams.

## 2. Searchable Blind Indexes

- Mark searchable sensitive fields `@blind_index` in `.choreo`.
- Compute deterministic salted HMAC tokens via `eventsalsa.dev/encryption/hash` and expose a separate non-PII summary decoder (keyed by `pe.EventVersion`) for read-model projections so queries match indexed tokens without decrypting PII.

## 3. Secrets, Edge Auth & Transport Hygiene

- Authenticate callers with real cryptographic credentials (JWT/OIDC, mTLS, HMAC bearer tokens, or webhook signatures) in `http/` / `grpc/` and enforce coarse `401` / `403` gates before `command.Bus`. Never ship test-only actor override headers (such as `X-Test-Actor`) in production transport packages.
- Pair positive integration scenarios with explicit `401` / `403` edge rejection tests and extract traced actors exclusively in `integration_test/` via `trace.WithActorExtractor`.
- Never log decrypted payloads, raw tokens, or DEKs in `ObservabilityMiddleware` or integration trace metadata.
- Run `gosec ./...` (or `gosec -exclude-generated ./...` when generated transport code such as `*.pb.go` is present) and `govulncheck ./...` across all Go modules before opening or merging changes.
