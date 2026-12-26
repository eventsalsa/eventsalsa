# Changelog

## [0.0.5](https://github.com/eventsalsa/eventsalsa/compare/cqrs/persistence/postgres/v0.0.4...cqrs/persistence/postgres/v0.0.5) (2026-12-26)


### Bug Fixes

* **deps:** bump downstream module go.mod pins to latest releases ([#691](https://github.com/eventsalsa/eventsalsa/issues/691)) ([e91a420](https://github.com/eventsalsa/eventsalsa/commit/e91a42040b34a96f83edf97ae9c875257f33db36))

## [0.0.4](https://github.com/eventsalsa/eventsalsa/compare/cqrs/persistence/postgres/v0.0.3...cqrs/persistence/postgres/v0.0.4) (2026-12-25)


### ⚠ BREAKING CHANGES

* **cqrs:** remove WithMaskRejections and make snapshot save errors fail loudly by default ([#667](https://github.com/eventsalsa/eventsalsa/issues/667))

### Bug Fixes

* **cqrs:** enforce strict IDs, retry config, event versions, causation, and envelope encryption ([#676](https://github.com/eventsalsa/eventsalsa/issues/676)) ([3f68c76](https://github.com/eventsalsa/eventsalsa/commit/3f68c76ac919c2a6c55317b5a07c5ad634f4cba2))
* **cqrs:** enforce strict tx options, chain, scope, and cleanup ([#680](https://github.com/eventsalsa/eventsalsa/issues/680)) ([dcf0b72](https://github.com/eventsalsa/eventsalsa/commit/dcf0b72bab4653f7d6e0d468b112314b0864222d)), refs [#642](https://github.com/eventsalsa/eventsalsa/issues/642) [#643](https://github.com/eventsalsa/eventsalsa/issues/643) [#644](https://github.com/eventsalsa/eventsalsa/issues/644) [#645](https://github.com/eventsalsa/eventsalsa/issues/645)
* **cqrs:** remove WithMaskRejections and make snapshot save errors fail loudly by default ([#667](https://github.com/eventsalsa/eventsalsa/issues/667)) ([72141be](https://github.com/eventsalsa/eventsalsa/commit/72141be43a3c2f5fa88e88e6dc21de09e1cfbde4))
* **snapshot:** enforce strict gzip arity and upfront level validation ([#686](https://github.com/eventsalsa/eventsalsa/issues/686)) ([302500f](https://github.com/eventsalsa/eventsalsa/commit/302500fa75d1709fa62ff1293c207ed430d97668)), refs [#629](https://github.com/eventsalsa/eventsalsa/issues/629)
* **snapshot:** enforce strict policy, store, migrate-gen CLI, and pgident contracts ([#670](https://github.com/eventsalsa/eventsalsa/issues/670)) ([12960ac](https://github.com/eventsalsa/eventsalsa/commit/12960acf901c53c13a58e4db28f26cb091adc4a5))

## [0.0.3](https://github.com/eventsalsa/eventsalsa/compare/cqrs/persistence/postgres/v0.0.2...cqrs/persistence/postgres/v0.0.3) (2026-12-18)


### ⚠ BREAKING CHANGES

* **snapshot,cqrs:** explicit tx/PayloadMeta snapshots and zero-ctx-tx cqrs/persistence/postgres ([#201](https://github.com/eventsalsa/eventsalsa/issues/201))

### Features

* **snapshot,cqrs:** explicit tx/PayloadMeta snapshots and zero-ctx-tx cqrs/persistence/postgres ([#201](https://github.com/eventsalsa/eventsalsa/issues/201)) ([f1003c5](https://github.com/eventsalsa/eventsalsa/commit/f1003c5b34f71b47b79c84714f8312c7a8f412bc))


### Bug Fixes

* **deps:** bump cqrs/persistence/postgres to Wave 1 releases and re-enable release-please ([#207](https://github.com/eventsalsa/eventsalsa/issues/207)) ([df80fda](https://github.com/eventsalsa/eventsalsa/commit/df80fda821da1fbf803aeb1b1c1e09124c3a2540))

## [0.0.2](https://github.com/eventsalsa/eventsalsa/compare/cqrs/persistence/postgres/v0.0.1...cqrs/persistence/postgres/v0.0.2) (2026-12-01)


### ⚠ BREAKING CHANGES

* **deps:** Exported UUID types in store (Event.EventID, PersistedEvent.EventID), consumer (Daemon.ID, DaemonStats.InstanceID, Observer.OnRebalance, postgres DAL types), and cqrs/persistence/postgres (EventRepositoryConfig.IDGen, TxEventRepositoryConfig.IDGen) now use Go 1.27 stdlib uuid.UUID instead of github.com/google/uuid.UUID.
* **consumer:** renames module eventsalsa.dev/projector to eventsalsa.dev/consumer, removes deprecated FilterStreamTypes/FilterEventTypes, renames Projection/BatchProjection to TxProjection/TxBatchProjection, updates Registry/Observer symbols, and changes default Postgres coordination tables to consumer_*.

### Bug Fixes

* **deps:** bump Wave 3 modules to Wave 1/2 releases and re-enable in release-please ([#67](https://github.com/eventsalsa/eventsalsa/issues/67)) ([6749837](https://github.com/eventsalsa/eventsalsa/commit/67498370362a8c7eb797f2cb8832110719d9e8c6))


### Miscellaneous Chores

* **deps:** migrate from github.com/google/uuid to Go 1.27 stdlib uuid ([#62](https://github.com/eventsalsa/eventsalsa/issues/62)) ([58e4f0e](https://github.com/eventsalsa/eventsalsa/commit/58e4f0e98fe7e3a085fc8b39055a812e62b7959e)), closes [#55](https://github.com/eventsalsa/eventsalsa/issues/55)


### Code Refactoring

* **consumer:** rename projector to consumer and align handler APIs ([c5e2a7f](https://github.com/eventsalsa/eventsalsa/commit/c5e2a7f6d3a33ca6d0374d641833a42eeb9375d3))

## 0.0.1 (2026-11-28)


### Features

* **cqrs/persistence/postgres:** prepare initial v0.0.1 release and dependabot config ([#52](https://github.com/eventsalsa/eventsalsa/issues/52)) ([8ef102f](https://github.com/eventsalsa/eventsalsa/commit/8ef102fb9e27dc0be52acd8e91750bf0a8d82e0f))
