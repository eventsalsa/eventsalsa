# Changelog

> **Monorepo Cutover (`v0.1.0`+):** After `v0.0.6`, `encryption` moved from `github.com/eventsalsa/encryption` into [`github.com/eventsalsa/eventsalsa`](https://github.com/eventsalsa/eventsalsa) under `eventsalsa.dev/encryption` (with `kek/awskms` and `kek/gcpkms` tagged starting at `v0.0.1`). Historical entries below are preserved from the original repository.

## [0.7.0](https://github.com/eventsalsa/eventsalsa/compare/encryption/v0.6.0...encryption/v0.7.0) (2026-12-25)


### ⚠ BREAKING CHANGES

* **encryption:** local.Option now returns error (func(*Wrapper) error) and local.NewWrapper/WithCipher reject nil inputs; postgres.Store validates non-empty scope and scopeID before querying; postgres/migrations.SQL and GeneratePostgres require explicit valid Schema/Table and paths; (*encryption.EncryptedKey).KeyScope() panics on a nil receiver. See encryption/UPGRADING.md for migration steps.

### Bug Fixes

* **encryption:** enforce strict config, cachectl, and store validation ([#671](https://github.com/eventsalsa/eventsalsa/issues/671)) ([f2e177f](https://github.com/eventsalsa/eventsalsa/commit/f2e177f4cd78ced5de8dd96e8ac16db9dd260f11))
* **encryption:** enforce strict options, deterministic key loading, explicit migration config, typed LRU list, and nil-receiver panic ([#682](https://github.com/eventsalsa/eventsalsa/issues/682)) ([ad8a5ba](https://github.com/eventsalsa/eventsalsa/commit/ad8a5ba0edaa95d74fefffb6eed07e7b7af2775d))


### Documentation

* **encryption:** pin v0.7.0 in UPGRADING.md ([544fd36](https://github.com/eventsalsa/eventsalsa/commit/544fd3664dfa9acda18cb2793f28028ce64c83a7))

## [0.6.0](https://github.com/eventsalsa/eventsalsa/compare/encryption/v0.5.0...encryption/v0.6.0) (2026-12-25)


### ⚠ BREAKING CHANGES

* **encryption:** hash.NewHMACHasher now returns (*hash.HMACHasher, error) and returns an error wrapping encryption.ErrInvalidConfig when key is empty.

### Bug Fixes

* **encryption:** guard CachingKeyring with invalidation epoch and deferred commit writes ([#423](https://github.com/eventsalsa/eventsalsa/issues/423)) ([ca64baa](https://github.com/eventsalsa/eventsalsa/commit/ca64baa6b47b7dafe49cf40c06a833245077e156)), refs [#372](https://github.com/eventsalsa/eventsalsa/issues/372)
* **encryption:** guard RotateKey across DeleteKeys+CreateKey and concurrent rotation ([#466](https://github.com/eventsalsa/eventsalsa/issues/466)) ([040f089](https://github.com/eventsalsa/eventsalsa/commit/040f089e475f37dae565ac7a189abb958bbbbbad)), refs [#375](https://github.com/eventsalsa/eventsalsa/issues/375)
* **encryption:** quote SQL identifiers and check session closed before base64 decode ([#465](https://github.com/eventsalsa/eventsalsa/issues/465)) ([054abff](https://github.com/eventsalsa/eventsalsa/commit/054abffff9a0301e5775b0354eb42c58498b85a8)), refs [#379](https://github.com/eventsalsa/eventsalsa/issues/379)
* **encryption:** return error on empty key and copy key slice in hash.NewHMACHasher ([#438](https://github.com/eventsalsa/eventsalsa/issues/438)) ([aa671e2](https://github.com/eventsalsa/eventsalsa/commit/aa671e2de9a48a6353a927badc2223ed569ce0ee)), refs [#374](https://github.com/eventsalsa/eventsalsa/issues/374)
* **encryption:** use GREATEST(clock_timestamp(), created_at) for revoked_at in RotateKey and RevokeKeys ([#425](https://github.com/eventsalsa/eventsalsa/issues/425)) ([19fa5a6](https://github.com/eventsalsa/eventsalsa/commit/19fa5a6d4d4c9ab4541aecedbe3c6e24093407d2)), refs [#373](https://github.com/eventsalsa/eventsalsa/issues/373)

## [0.5.0](https://github.com/eventsalsa/eventsalsa/compare/encryption/v0.4.0...encryption/v0.5.0) (2026-12-22)


### Features

* **encryption:** add stateless Seal and Open envelope helpers ([#296](https://github.com/eventsalsa/eventsalsa/issues/296)) ([f5d5122](https://github.com/eventsalsa/eventsalsa/commit/f5d512232b06ff7e60e36dacd295954ecf834670)), refs [#206](https://github.com/eventsalsa/eventsalsa/issues/206)

## [0.4.0](https://github.com/eventsalsa/eventsalsa/compare/encryption/v0.3.0...encryption/v0.4.0) (2026-12-21)


### Features

* **encryption/postgres:** export IsDestroyed helper for tombstone checks ([#253](https://github.com/eventsalsa/eventsalsa/issues/253)) ([0125ae3](https://github.com/eventsalsa/eventsalsa/commit/0125ae3ef02ca40a1cdfe57a35c4cd1d94d26317)), refs [#249](https://github.com/eventsalsa/eventsalsa/issues/249)

## [0.3.0](https://github.com/eventsalsa/eventsalsa/compare/encryption/v0.2.0...encryption/v0.3.0) (2026-12-21)


### ⚠ BREAKING CHANGES

* **encryption:** Requires applying additive migration 002_encryption_keys_tombstones.sql (or regenerating via migrate-gen). CreateKey and RotateKey now return encryption.ErrKeyDestroyed after DestroyKeys (including when DestroyKeys ran on an empty scope), and DestroyKeys rejects empty scope/scopeID with encryption.ErrInvalidConfig.

### Features

* **encryption:** add DeleteKeys for reusable scopes without tombstones ([#243](https://github.com/eventsalsa/eventsalsa/issues/243)) ([b4795c6](https://github.com/eventsalsa/eventsalsa/commit/b4795c6cc442ab9b08a772a658c7e857e31fe7f0))
* **encryption:** add native erasure tombstones ([#238](https://github.com/eventsalsa/eventsalsa/issues/238)) ([fd89159](https://github.com/eventsalsa/eventsalsa/commit/fd89159aa245457ec0a30c82a3f86b0501cea652)), refs [#233](https://github.com/eventsalsa/eventsalsa/issues/233)


### Bug Fixes

* **encryption/postgres:** validate scope and scopeID up front in RotateKey ([#247](https://github.com/eventsalsa/eventsalsa/issues/247)) ([e0d73e5](https://github.com/eventsalsa/eventsalsa/commit/e0d73e585a7f7f4789342d27f785fc1fb2ae87e9))

## [0.2.0](https://github.com/eventsalsa/eventsalsa/compare/encryption/v0.1.0...encryption/v0.2.0) (2026-12-01)


### ⚠ BREAKING CHANGES

* **deps:** Exported UUID types in store (Event.EventID, PersistedEvent.EventID), consumer (Daemon.ID, DaemonStats.InstanceID, Observer.OnRebalance, postgres DAL types), and cqrs/persistence/postgres (EventRepositoryConfig.IDGen, TxEventRepositoryConfig.IDGen) now use Go 1.27 stdlib uuid.UUID instead of github.com/google/uuid.UUID.
* **consumer:** renames module eventsalsa.dev/projector to eventsalsa.dev/consumer, removes deprecated FilterStreamTypes/FilterEventTypes, renames Projection/BatchProjection to TxProjection/TxBatchProjection, updates Registry/Observer symbols, and changes default Postgres coordination tables to consumer_*.

### Miscellaneous Chores

* **deps:** migrate from github.com/google/uuid to Go 1.27 stdlib uuid ([#62](https://github.com/eventsalsa/eventsalsa/issues/62)) ([58e4f0e](https://github.com/eventsalsa/eventsalsa/commit/58e4f0e98fe7e3a085fc8b39055a812e62b7959e)), closes [#55](https://github.com/eventsalsa/eventsalsa/issues/55)


### Code Refactoring

* **consumer:** rename projector to consumer and align handler APIs ([c5e2a7f](https://github.com/eventsalsa/eventsalsa/commit/c5e2a7f6d3a33ca6d0374d641833a42eeb9375d3))

## [0.1.0](https://github.com/eventsalsa/eventsalsa/compare/encryption/v0.0.6...encryption/v0.1.0) (2026-11-19)


### ⚠ BREAKING CHANGES

* **encryption/kek:** Module path moved to eventsalsa.dev/encryption/kek/gcpkms requiring eventsalsa.dev/encryption v0.1.0.
* **encryption/kek:** Module path moved to eventsalsa.dev/encryption/kek/awskms requiring eventsalsa.dev/encryption v0.1.0.
* **encryption:** Module path changed from github.com/eventsalsa/encryption to eventsalsa.dev/encryption.

### Features

* **encryption/kek:** initialize awskms submodule at eventsalsa.dev ([fae67a3](https://github.com/eventsalsa/eventsalsa/commit/fae67a303def5022bbded4cddf407e97d329e461))
* **encryption/kek:** initialize gcpkms submodule at eventsalsa.dev ([d34894e](https://github.com/eventsalsa/eventsalsa/commit/d34894e9d3a869c2c24213b360c4dd3fdfd2cf44))
* **encryption:** migrate to eventsalsa.dev/encryption and enforce strict lint ([29b0d43](https://github.com/eventsalsa/eventsalsa/commit/29b0d432f8eb2bc436f1037082d1455667a8be49))


### Bug Fixes

* **deps:** bump encryption dependencies (pgx v5.13.0, testcontainers v0.45.0) ([#9](https://github.com/eventsalsa/eventsalsa/issues/9)) ([c40928f](https://github.com/eventsalsa/eventsalsa/commit/c40928f42ba1f2f4176f5fd57f2cd4898c7e05ef))
* **deps:** bump github.com/jackc/pgx/v5 from 5.12.0 to 5.13.0 in /encryption/examples ([#6](https://github.com/eventsalsa/eventsalsa/issues/6)) ([7ff25b5](https://github.com/eventsalsa/eventsalsa/commit/7ff25b5f6cc5c5b26120948bb69923b84060930a))

## [0.0.6](https://github.com/eventsalsa/encryption/compare/v0.0.5...v0.0.6) (2026-10-15)


### ⚠ BREAKING CHANGES

* redesign envelope encryption for KMS-native KEK providers ([#17](https://github.com/eventsalsa/encryption/issues/17))

### Features

* redesign envelope encryption for KMS-native KEK providers ([#17](https://github.com/eventsalsa/encryption/issues/17)) ([7ff377c](https://github.com/eventsalsa/encryption/commit/7ff377c66d331be3701a194c1b78cfd81e3dcbaa))

## [0.0.5](https://github.com/eventsalsa/encryption/compare/v0.0.4...v0.0.5) (2026-08-31)


### ⚠ BREAKING CHANGES

* pure in-memory envelope crypto and consolidated postgres keystore ([#10](https://github.com/eventsalsa/encryption/issues/10))

### Refactoring

* pure in-memory envelope crypto and consolidated postgres keystore ([#10](https://github.com/eventsalsa/encryption/issues/10)) ([a56398e](https://github.com/eventsalsa/encryption/commit/a56398ee5a91d907e3b3a6f38d9ba6406f12f2e0))

## v0.0.4 - 2026-06-07

### Added

- Migrated database keystore and transaction utilities to native `pgx/v5` (#7).

### Changed

- Migrated repository agent instructions and workflow configuration (#6).

## v0.0.3 - 2026-04-18

### Added

- Added `(*postgres.Store).RewrapSystemKeys`, a PostgreSQL administrative API for re-encrypting stored DEKs from one system key ID to another in short batches, with dry-run support and progress counters.

### Changed

- Updated the README to document the PostgreSQL system-key rewrap workflow, including the recommended operator sequence and why rewrap remains a library API instead of a built-in CLI.
- Expanded PostgreSQL coverage for system-key rewrap option validation, dry runs, idempotency, concurrent runs, and historical ciphertext decryptability after retiring the old key.
- Expanded `make check` into the full truthful local validation suite and widened integration-tagged test coverage to `go test -race -count=1 -tags=integration ./...`.
- Clarified repository contributor context so `make check` matches the locally runnable required checks, with GitHub-only CodeQL called out separately.

## v0.0.2 - 2026-04-17

### Added

- Added `cmd/migrate-gen`, a stable CLI entrypoint for generating or printing the PostgreSQL encryption keystore migration.
- Added package helpers in `keystore/postgres/migrations` for rendering and writing migration SQL with `postgres.Config` schema and table overrides.

### Changed

- Updated the README to document the CLI-first migration flow and the package-based advanced alternative.

### Fixed

- Pinned the GitHub Actions gosec step to `securego/gosec@v2.25.0`, fixing workflow resolution failures caused by the missing `v2` ref.

## v0.0.1 - 2026-04-16

### Added

- Initial release of envelope encryption library with AES-256-GCM cipher, system keyring, and PostgreSQL keystore.
