# Changelog

> **Module Continuity:** Originally released as `eventsalsa/worker` (`v0.0.1`–`v0.1.0`) and `eventsalsa/projector` (`v0.2.0`–`v0.5.0` at `github.com/eventsalsa/projector`, `v0.6.0`–`v0.7.0` at `eventsalsa.dev/projector`), renamed to `eventsalsa.dev/consumer` in `v0.8.0`+ inside [`github.com/eventsalsa/eventsalsa`](https://github.com/eventsalsa/eventsalsa). Historical entries below are preserved.

## [0.10.1](https://github.com/eventsalsa/eventsalsa/compare/consumer/v0.10.0...consumer/v0.10.1) (2026-12-26)


### Bug Fixes

* **deps:** bump downstream module go.mod pins to latest releases ([#691](https://github.com/eventsalsa/eventsalsa/issues/691)) ([e91a420](https://github.com/eventsalsa/eventsalsa/commit/e91a42040b34a96f83edf97ae9c875257f33db36))

## [0.10.0](https://github.com/eventsalsa/eventsalsa/compare/consumer/v0.9.2...consumer/v0.10.0) (2026-12-25)


### ⚠ BREAKING CHANGES

* **consumer:** fail loudly on invalid config, strategies, dispatchers, and missing checkpoints ([#668](https://github.com/eventsalsa/eventsalsa/issues/668))

### Bug Fixes

* **consumer:** enforce strict migration, observer, postgres, and config validation ([#684](https://github.com/eventsalsa/eventsalsa/issues/684)) ([540bf5b](https://github.com/eventsalsa/eventsalsa/commit/540bf5b6aab3e559b0b1610051c7083a80ba6552))
* **consumer:** enforce strict validation, helpers, and unregistered handler observer ([#674](https://github.com/eventsalsa/eventsalsa/issues/674)) ([ea5a0f9](https://github.com/eventsalsa/eventsalsa/commit/ea5a0f95b5c9ab4658bac45bc0dc0ec3f2f77e99))
* **consumer:** fail loudly on invalid config, strategies, dispatchers, and missing checkpoints ([#668](https://github.com/eventsalsa/eventsalsa/issues/668)) ([b2f6bf6](https://github.com/eventsalsa/eventsalsa/commit/b2f6bf6035eed3b39e34f8b4fd3701c22e90ae61))

## [0.9.2](https://github.com/eventsalsa/eventsalsa/compare/consumer/v0.9.1...consumer/v0.9.2) (2026-12-25)


### Bug Fixes

* **consumer:** allow WithMaxConsecutiveFailures(0) to disable fatal shutdown ([#458](https://github.com/eventsalsa/eventsalsa/issues/458)) ([2feeb70](https://github.com/eventsalsa/eventsalsa/commit/2feeb702af5468d6a708727ef90873905729f23c))
* **consumer:** close leader connection in dropLeaderConnection ([#419](https://github.com/eventsalsa/eventsalsa/issues/419)) ([4f2a55c](https://github.com/eventsalsa/eventsalsa/commit/4f2a55c9229e5f0e8c45580835b355d4ba502630)), refs [#363](https://github.com/eventsalsa/eventsalsa/issues/363)
* **consumer:** count only batch failures toward WithMaxRetries ([#422](https://github.com/eventsalsa/eventsalsa/issues/422)) ([089c62b](https://github.com/eventsalsa/eventsalsa/commit/089c62b705743b94ae9fd6bac0879947bff94d6e)), refs [#365](https://github.com/eventsalsa/eventsalsa/issues/365)
* **consumer:** drain handlers and leader loop before RemoveInstance ([#421](https://github.com/eventsalsa/eventsalsa/issues/421)) ([039313b](https://github.com/eventsalsa/eventsalsa/commit/039313bb0c8702cc577e262604e462ca4f9150ee)), refs [#364](https://github.com/eventsalsa/eventsalsa/issues/364)
* **consumer:** fence lease SetAssignments and fix ensureLeaderConn race/leak ([#461](https://github.com/eventsalsa/eventsalsa/issues/461)) ([f017ffc](https://github.com/eventsalsa/eventsalsa/commit/f017ffc7965bb3986fc069631376d55cc2cfda4b))
* **consumer:** parse quoted table names in migrations and guard out-of-order lag ([#459](https://github.com/eventsalsa/eventsalsa/issues/459)) ([d03a9cb](https://github.com/eventsalsa/eventsalsa/commit/d03a9cbb2ab01254e0ac2e7e80e4bbaf55985803)), refs [#371](https://github.com/eventsalsa/eventsalsa/issues/371)
* **consumer:** preserve retry backoff across dispatcher wakeups ([#424](https://github.com/eventsalsa/eventsalsa/issues/424)) ([66645b9](https://github.com/eventsalsa/eventsalsa/commit/66645b97b07470b62eea7a5688d0cc28a4991197)), refs [#366](https://github.com/eventsalsa/eventsalsa/issues/366)
* **consumer:** quote LISTEN channel and back off on LISTEN failures ([#460](https://github.com/eventsalsa/eventsalsa/issues/460)) ([60fcfeb](https://github.com/eventsalsa/eventsalsa/commit/60fcfebe15f55ad5dee4d0ed3517b1f387ec1f47))
* **consumer:** wait for listenNotify goroutine to exit in NotifyDispatcher.Start ([#462](https://github.com/eventsalsa/eventsalsa/issues/462)) ([492a9ba](https://github.com/eventsalsa/eventsalsa/commit/492a9ba77861ae324ed85728125faf709addf2ca))

## [0.9.1](https://github.com/eventsalsa/eventsalsa/compare/consumer/v0.9.0...consumer/v0.9.1) (2026-12-22)


### Bug Fixes

* **kit:** add Iter 7 projection, CQRS bypass, file stacking, and skill refinements ([#289](https://github.com/eventsalsa/eventsalsa/issues/289)) ([5abd951](https://github.com/eventsalsa/eventsalsa/commit/5abd951be4636c58e8c131d08b4bf8220ed7bfe2))

## [0.9.0](https://github.com/eventsalsa/eventsalsa/compare/consumer/v0.8.2...consumer/v0.9.0) (2026-12-22)


### Features

* **consumer,docs,kit:** add transactional TxReactor handler shape ([#284](https://github.com/eventsalsa/eventsalsa/issues/284)) ([d70f737](https://github.com/eventsalsa/eventsalsa/commit/d70f73769f61a2a4aa121b549804377c9ce2d7cc)), refs [#278](https://github.com/eventsalsa/eventsalsa/issues/278)

## [0.8.2](https://github.com/eventsalsa/eventsalsa/compare/consumer/v0.8.1...consumer/v0.8.2) (2026-12-14)


### Bug Fixes

* **consumer:** default Reactor registrations to StartFromHead ([#111](https://github.com/eventsalsa/eventsalsa/issues/111)) ([8c749d0](https://github.com/eventsalsa/eventsalsa/commit/8c749d0333438ca581c548a19ce8b9a551f8d255))

## [0.8.1](https://github.com/eventsalsa/eventsalsa/compare/consumer/v0.8.0...consumer/v0.8.1) (2026-12-12)


### Bug Fixes

* **consumer:** add WaitReady startup synchronization and rebalance assignment wakeup ([#76](https://github.com/eventsalsa/eventsalsa/issues/76)) ([639b104](https://github.com/eventsalsa/eventsalsa/commit/639b104716c1d721d221a13a95a7bbf0b04ede51))
* **consumer:** scope advisory leader lock keys per table namespace ([#74](https://github.com/eventsalsa/eventsalsa/issues/74)) ([ec2b12f](https://github.com/eventsalsa/eventsalsa/commit/ec2b12fa0dfe3325fb5622cb185dd54df3ab69c5))

## 0.8.0 (2026-12-01)


### ⚠ BREAKING CHANGES

* **deps:** Exported UUID types in store (Event.EventID, PersistedEvent.EventID), consumer (Daemon.ID, DaemonStats.InstanceID, Observer.OnRebalance, postgres DAL types), and cqrs/persistence/postgres (EventRepositoryConfig.IDGen, TxEventRepositoryConfig.IDGen) now use Go 1.27 stdlib uuid.UUID instead of github.com/google/uuid.UUID.
* **consumer:** renames module eventsalsa.dev/projector to eventsalsa.dev/consumer, removes deprecated FilterStreamTypes/FilterEventTypes, renames Projection/BatchProjection to TxProjection/TxBatchProjection, updates Registry/Observer symbols, and changes default Postgres coordination tables to consumer_*.

### Features

* **consumer:** add initial start position options for handlers ([10b51b7](https://github.com/eventsalsa/eventsalsa/commit/10b51b71672d3d12c5c7c882cf6ab8c6167d8cbf))
* **consumer:** add Reactor, partial-batch commit, and bounded retries ([a69bffb](https://github.com/eventsalsa/eventsalsa/commit/a69bffbbe055b7de705b8ec01b1b1467d2e574ee))


### Bug Fixes

* **deps:** bump Wave 2 modules to Wave 1 releases and re-enable in release-please ([#65](https://github.com/eventsalsa/eventsalsa/issues/65)) ([89449d9](https://github.com/eventsalsa/eventsalsa/commit/89449d9c4bfda17aa2190546106a93f7093f97dc))


### Miscellaneous Chores

* **deps:** migrate from github.com/google/uuid to Go 1.27 stdlib uuid ([#62](https://github.com/eventsalsa/eventsalsa/issues/62)) ([58e4f0e](https://github.com/eventsalsa/eventsalsa/commit/58e4f0e98fe7e3a085fc8b39055a812e62b7959e)), closes [#55](https://github.com/eventsalsa/eventsalsa/issues/55)


### Code Refactoring

* **consumer:** rename projector to consumer and align handler APIs ([c5e2a7f](https://github.com/eventsalsa/eventsalsa/commit/c5e2a7f6d3a33ca6d0374d641833a42eeb9375d3))

## [0.7.0](https://github.com/eventsalsa/eventsalsa/compare/projector/v0.6.0...projector/v0.7.0) (2026-11-19)


### ⚠ BREAKING CHANGES

* **store,projector:** EventReader.ReadEvents now takes store.Cursor and GlobalPositionReader is replaced by HeadReader; projection_checkpoints requires last_transaction_id (xid8) and gap/frontier options and projection_gap_skips are removed.

### Features

* **store,projector:** replace gap heuristics with MVCC visibility horizon ([#20](https://github.com/eventsalsa/eventsalsa/issues/20)) ([b8e51c0](https://github.com/eventsalsa/eventsalsa/commit/b8e51c02318b882f9bbb0b5500a77a926b6c72ee))

## [0.6.0](https://github.com/eventsalsa/eventsalsa/compare/projector/v0.5.0...projector/v0.6.0) (2026-11-19)


### ⚠ BREAKING CHANGES

* **projector:** Module path changed from github.com/eventsalsa/projector to eventsalsa.dev/projector requiring eventsalsa.dev/store v0.3.0.

### Features

* **projector:** migrate to eventsalsa.dev/projector and Go 1.27.4 ([96d992c](https://github.com/eventsalsa/eventsalsa/commit/96d992cdbcc227b8d47877fc96607fbc73d23a2d))

## [0.5.0](https://github.com/eventsalsa/projector/compare/v0.4.0...v0.5.0) (2026-10-11)


### Features

* **projector:** add detached projections and a registry builder ([#19](https://github.com/eventsalsa/projector/issues/19)) ([f17cd1a](https://github.com/eventsalsa/projector/commit/f17cd1ae5fffb4b1c56af9c83a3f69e79cf70ae3))
* **projector:** add error classification and per-projection failure policy ([#23](https://github.com/eventsalsa/projector/issues/23)) ([bfd156f](https://github.com/eventsalsa/projector/commit/bfd156ff39ccb95c009cd6abf6932b6f63aadb55))
* **projector:** infer handler shapes in FromProjections ([4ca07c2](https://github.com/eventsalsa/projector/commit/4ca07c268b660843521a3fb0b516ce7676466036))


### Bug Fixes

* **projector:** avoid racing the leader connection on forced shutdown ([#24](https://github.com/eventsalsa/projector/issues/24)) ([e2e6652](https://github.com/eventsalsa/projector/commit/e2e665212f5489f4d46e4760b52ad2b75915918b))
* **projector:** give the detached checkpoint its own timeout budget ([48d66b8](https://github.com/eventsalsa/projector/commit/48d66b8d83e2394e19201ea79d1ef903d6abe8d4))

## [0.4.0](https://github.com/eventsalsa/projector/compare/v0.3.0...v0.4.0) (2026-08-22)


### Features

* **daemon:** refine lifecycle and coordination for errgroup compatibility ([8ffb003](https://github.com/eventsalsa/projector/commit/8ffb003ce1978d6f342020b7f64a5322b9cfa2fd))

## [0.3.0](https://github.com/eventsalsa/projector/compare/v0.2.0...v0.3.0) (2026-08-22)


### Features

* **observer:** introduce pluggable telemetry and lifecycle observer ([7dd0852](https://github.com/eventsalsa/projector/commit/7dd08526b389d56e08f729777e5d7cc93cfc8a28))

## [0.2.0](https://github.com/eventsalsa/projector/compare/v0.1.0...v0.2.0) (2026-08-21)


### Features

* **projector:** rename worker to projector and upgrade to store v0.2.0 ([#13](https://github.com/eventsalsa/projector/issues/13)) ([312f2fe](https://github.com/eventsalsa/projector/commit/312f2fe87d6717ad86f01cd7c34f9580fe4b40ac))

## [0.1.0](https://github.com/eventsalsa/worker/compare/v0.0.3...v0.1.0) (2026-08-20)


### ⚠ BREAKING CHANGES

* **worker:** replace aggregate terminology with stream across consumer contracts and event filtering

### Code Refactoring

* **worker:** align with stream terminology and upgrade store to v0.1.0 ([#11](https://github.com/eventsalsa/worker/issues/11)) ([e07b3c9](https://github.com/eventsalsa/worker/commit/e07b3c93f5e389b074a721b169a9d67119cacb9e))

## v0.0.2

### Added

- Added `cmd/migrate-gen`, a stable CLI entrypoint for generating worker infrastructure migrations with the same defaults and table-name overrides as `migrations.Config`.

### Documentation

- Documented the quick CLI flow and the package-level migration API in `README.md` and `migrations` package docs.
