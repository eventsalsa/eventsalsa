# Changelog

> **Monorepo Cutover (`v0.3.0`+):** After `v0.2.0`, `store` moved from `github.com/eventsalsa/store` into [`github.com/eventsalsa/eventsalsa`](https://github.com/eventsalsa/eventsalsa) under the vanity import path `eventsalsa.dev/store`. Historical entries below are preserved from the original repository.

## [0.9.0](https://github.com/eventsalsa/eventsalsa/compare/store/v0.8.1...store/v0.9.0) (2026-12-25)


### ⚠ BREAKING CHANGES

* **store:** reject non-positive ReadEvents limit, module detection errors, and ambiguous imports ([#664](https://github.com/eventsalsa/eventsalsa/issues/664))

### Bug Fixes

* **store:** enforce strict eventmap errors and NullString semantics ([#672](https://github.com/eventsalsa/eventsalsa/issues/672)) ([06055b6](https://github.com/eventsalsa/eventsalsa/commit/06055b6862cbe037e424319a5e8c358670b88f5e))
* **store:** enforce strict eventmap, migrations, and constraint checks ([#685](https://github.com/eventsalsa/eventsalsa/issues/685)) ([ba46f47](https://github.com/eventsalsa/eventsalsa/commit/ba46f47345f47ffb6564c244ba9519950d194d9b))
* **store:** reject non-positive ReadEvents limit, module detection errors, and ambiguous imports ([#664](https://github.com/eventsalsa/eventsalsa/issues/664)) ([d5d678b](https://github.com/eventsalsa/eventsalsa/commit/d5d678b89f1928844a0f41c5214a18ca14e19be8)), refs [#560](https://github.com/eventsalsa/eventsalsa/issues/560) [#561](https://github.com/eventsalsa/eventsalsa/issues/561) [#562](https://github.com/eventsalsa/eventsalsa/issues/562)

## [0.8.1](https://github.com/eventsalsa/eventsalsa/compare/store/v0.8.0...store/v0.8.1) (2026-12-25)


### Bug Fixes

* **store:** fix pg_partman 5.0 p_type, SQL literal escaping, and create_parent idempotency ([#418](https://github.com/eventsalsa/eventsalsa/issues/418)) ([c2db5b1](https://github.com/eventsalsa/eventsalsa/commit/c2db5b1c796f45076528765949a112a57bab131a)), refs [#355](https://github.com/eventsalsa/eventsalsa/issues/355)
* **store:** guard FromV upcast bypass and clone ToESEvents metadata ([#457](https://github.com/eventsalsa/eventsalsa/issues/457)) ([603d8e8](https://github.com/eventsalsa/eventsalsa/commit/603d8e84cc2a137d61046809306137d83addcaf5)), refs [#362](https://github.com/eventsalsa/eventsalsa/issues/362)
* **store:** handle quoted/long EventsTable identifiers and partition bound overflow ([#441](https://github.com/eventsalsa/eventsalsa/issues/441)) ([bfab66d](https://github.com/eventsalsa/eventsalsa/commit/bfab66df1a3039723c8f4ed614dd34debbaf4970)), refs [#356](https://github.com/eventsalsa/eventsalsa/issues/356)
* **store:** normalize empty NullString and tighten ErrDuplicateEventID matching ([#456](https://github.com/eventsalsa/eventsalsa/issues/456)) ([5628419](https://github.com/eventsalsa/eventsalsa/commit/5628419de66a347476236bb2a77cc2fe0eaf01cd))
* **store:** parse valid go.mod module directives in eventmap-gen ([#455](https://github.com/eventsalsa/eventsalsa/issues/455)) ([b338294](https://github.com/eventsalsa/eventsalsa/commit/b338294c5de604e551e40441c801662e350b5c10))
* **store:** reject invalid partitioning flags in migrate-gen ([#454](https://github.com/eventsalsa/eventsalsa/issues/454)) ([732dc17](https://github.com/eventsalsa/eventsalsa/commit/732dc1755cdddfd0422dd6a2f421135056ebcc4c))
* **store:** scope eventmap version extraction, reject duplicates, skip generics ([#440](https://github.com/eventsalsa/eventsalsa/issues/440)) ([8704fd6](https://github.com/eventsalsa/eventsalsa/commit/8704fd6e39accd60e47bb77e50829dcbd1a8d798)), refs [#357](https://github.com/eventsalsa/eventsalsa/issues/357)
* **store:** unify eventmap custom aliases, qualify AST types, prefer direct fields ([#442](https://github.com/eventsalsa/eventsalsa/issues/442)) ([751b4ff](https://github.com/eventsalsa/eventsalsa/commit/751b4ff96ee379db8987ac1a38255c254209b421)), refs [#358](https://github.com/eventsalsa/eventsalsa/issues/358)

## [0.8.0](https://github.com/eventsalsa/eventsalsa/compare/store/v0.7.0...store/v0.8.0) (2026-12-23)


### Features

* **store:** add native -upcast hook generation to eventmap-gen ([#308](https://github.com/eventsalsa/eventsalsa/issues/308)) ([6302514](https://github.com/eventsalsa/eventsalsa/commit/63025145dcbee380299c235b09b475f6da8602ad)), refs [#237](https://github.com/eventsalsa/eventsalsa/issues/237) [#277](https://github.com/eventsalsa/eventsalsa/issues/277)

## [0.7.0](https://github.com/eventsalsa/eventsalsa/compare/store/v0.6.0...store/v0.7.0) (2026-12-18)


### Features

* **store:** add -custom field-level codec hooks to eventmap-gen ([#203](https://github.com/eventsalsa/eventsalsa/issues/203)) ([5cdbf28](https://github.com/eventsalsa/eventsalsa/commit/5cdbf28549f6fad14dd92d1e643c68d9a8ff5042))

## [0.6.0](https://github.com/eventsalsa/eventsalsa/compare/store/v0.5.0...store/v0.6.0) (2026-12-01)


### ⚠ BREAKING CHANGES

* **deps:** Exported UUID types in store (Event.EventID, PersistedEvent.EventID), consumer (Daemon.ID, DaemonStats.InstanceID, Observer.OnRebalance, postgres DAL types), and cqrs/persistence/postgres (EventRepositoryConfig.IDGen, TxEventRepositoryConfig.IDGen) now use Go 1.27 stdlib uuid.UUID instead of github.com/google/uuid.UUID.
* **consumer:** renames module eventsalsa.dev/projector to eventsalsa.dev/consumer, removes deprecated FilterStreamTypes/FilterEventTypes, renames Projection/BatchProjection to TxProjection/TxBatchProjection, updates Registry/Observer symbols, and changes default Postgres coordination tables to consumer_*.

### Miscellaneous Chores

* **deps:** migrate from github.com/google/uuid to Go 1.27 stdlib uuid ([#62](https://github.com/eventsalsa/eventsalsa/issues/62)) ([58e4f0e](https://github.com/eventsalsa/eventsalsa/commit/58e4f0e98fe7e3a085fc8b39055a812e62b7959e)), closes [#55](https://github.com/eventsalsa/eventsalsa/issues/55)


### Code Refactoring

* **consumer:** rename projector to consumer and align handler APIs ([c5e2a7f](https://github.com/eventsalsa/eventsalsa/commit/c5e2a7f6d3a33ca6d0374d641833a42eeb9375d3))

## [0.5.0](https://github.com/eventsalsa/eventsalsa/compare/store/v0.4.0...store/v0.5.0) (2026-11-28)


### ⚠ BREAKING CHANGES

* **store:** store.Event.CorrelationID, store.PersistedEvent.CorrelationID, eventmap-gen WithCorrelationID, and the correlation_id SQL column and idx_events_correlation index have been removed; duplicate event_id violations now return store.ErrDuplicateEventID instead of store.ErrOptimisticConcurrency. See store/UPGRADING.md for zero-downtime v0.4.0 -> v0.5.0 migration steps.

### Features

* **store:** drop correlation_id, index trace_id, and harden store/eventmap APIs ([#29](https://github.com/eventsalsa/eventsalsa/issues/29)) ([33c7c47](https://github.com/eventsalsa/eventsalsa/commit/33c7c47812a08cc142d6347ed0cff244e4f3239b))

## [0.4.0](https://github.com/eventsalsa/eventsalsa/compare/store/v0.3.0...store/v0.4.0) (2026-11-19)


### ⚠ BREAKING CHANGES

* **store,projector:** EventReader.ReadEvents now takes store.Cursor and GlobalPositionReader is replaced by HeadReader; projection_checkpoints requires last_transaction_id (xid8) and gap/frontier options and projection_gap_skips are removed.

### Features

* **store,projector:** replace gap heuristics with MVCC visibility horizon ([#20](https://github.com/eventsalsa/eventsalsa/issues/20)) ([b8e51c0](https://github.com/eventsalsa/eventsalsa/commit/b8e51c02318b882f9bbb0b5500a77a926b6c72ee))

## [0.3.0](https://github.com/eventsalsa/eventsalsa/compare/store/v0.2.0...store/v0.3.0) (2026-11-19)


### ⚠ BREAKING CHANGES

* **store:** Module path changed from github.com/eventsalsa/store to eventsalsa.dev/store.

### Features

* **store:** migrate to eventsalsa.dev/store and add transaction_id xid8 ([282e142](https://github.com/eventsalsa/eventsalsa/commit/282e142d8a0ee39368c16ca1ec14a552ff904ace))


### Bug Fixes

* **deps:** bump store dependencies (pgx v5.13.0, testcontainers postgres v0.45.0) ([#8](https://github.com/eventsalsa/eventsalsa/issues/8)) ([2c20a53](https://github.com/eventsalsa/eventsalsa/commit/2c20a53464093e793a100a22b3ba8a098070bde7))

## [0.2.0](https://github.com/eventsalsa/store/compare/v0.1.0...v0.2.0) (2026-08-21)


### ⚠ BREAKING CHANGES

* remove consumer and scoped consumer interfaces ([#12](https://github.com/eventsalsa/store/issues/12))

### Code Refactoring

* remove consumer and scoped consumer interfaces ([#12](https://github.com/eventsalsa/store/issues/12)) ([ffa6faa](https://github.com/eventsalsa/store/commit/ffa6faaaeb33236cccb81b1d6180b885295eb227))

## [0.1.0](https://github.com/eventsalsa/store/compare/v0.0.4...v0.1.0) (2026-08-20)


### ⚠ BREAKING CHANGES

* **store:** replace aggregate terminology with stream across codebase

### Features

* range partitioning on global_position & authoritative stream_heads concurrency control ([#11](https://github.com/eventsalsa/store/issues/11)) ([ca1319c](https://github.com/eventsalsa/store/commit/ca1319ca3b7b8885e53f9e8d538915d9b5abc4ab))


### Code Refactoring

* **store:** replace aggregate terminology with stream across codebase ([#7](https://github.com/eventsalsa/store/issues/7)) ([b22759d](https://github.com/eventsalsa/store/commit/b22759d594e1d2ee36df95e22b60466e427212c0))

## [0.0.4](https://github.com/eventsalsa/store/compare/v0.0.3...v0.0.4) (2026-08-14)


### Bug Fixes

* **eventmap:** ensure deterministic FromESEvent switch cases and gofmt output ([#4](https://github.com/eventsalsa/store/issues/4)) ([aa4e6af](https://github.com/eventsalsa/store/commit/aa4e6af3b98d8b1c7b9392309839301075f430a2))

## [0.0.3](https://github.com/eventsalsa/store/compare/v0.0.2...v0.0.3) (2026-06-07)

### Bug Fixes

* **postgres:** support simple protocol JSONB parameter binding ([#3](https://github.com/eventsalsa/store/pull/3))

## [0.0.2](https://github.com/eventsalsa/store/compare/v0.0.1...v0.0.2) (2026-06-07)

### Code Refactoring

* **postgres:** migrate database/sql to native pgx/v5 ([#2](https://github.com/eventsalsa/store/pull/2))

### Miscellaneous Chores

* **agents:** convert GitHub Copilot instructions to workspace agent skills ([#1](https://github.com/eventsalsa/store/pull/1))

## 0.0.1 (2026-04-16)

### Features

* add initial eventsalsa store library
