# Changelog

> **Monorepo Cutover (`v0.0.2`+):** After `0.0.1`, `snapshot` moved from `github.com/eventsalsa/snapshot` into [`github.com/eventsalsa/eventsalsa`](https://github.com/eventsalsa/eventsalsa) under `eventsalsa.dev/snapshot`. Historical entries below are preserved from the original repository.

## [0.0.9](https://github.com/eventsalsa/eventsalsa/compare/snapshot/v0.0.8...snapshot/v0.0.9) (2026-12-26)


### Bug Fixes

* **deps:** bump downstream module go.mod pins to latest releases ([#691](https://github.com/eventsalsa/eventsalsa/issues/691)) ([e91a420](https://github.com/eventsalsa/eventsalsa/commit/e91a42040b34a96f83edf97ae9c875257f33db36))

## [0.0.8](https://github.com/eventsalsa/eventsalsa/compare/snapshot/v0.0.7...snapshot/v0.0.8) (2026-12-25)


### ⚠ BREAKING CHANGES

* **snapshot:** GzipWithMaxBytes now returns (PayloadTransformer, error) and rejects maxBytes <= 0. FailOnCorruptSnapshot=true now returns ErrCorruptSnapshot on invalid snapshot metadata.

### Bug Fixes

* **snapshot:** enforce strict corrupt metadata checks and reject non-positive gzip cap ([#663](https://github.com/eventsalsa/eventsalsa/issues/663)) ([f4089c5](https://github.com/eventsalsa/eventsalsa/commit/f4089c579978226dc5b82d9f7d0975a67d7f4fe7)), refs [#563](https://github.com/eventsalsa/eventsalsa/issues/563) [#564](https://github.com/eventsalsa/eventsalsa/issues/564)
* **snapshot:** enforce strict gzip arity and upfront level validation ([#686](https://github.com/eventsalsa/eventsalsa/issues/686)) ([302500f](https://github.com/eventsalsa/eventsalsa/commit/302500fa75d1709fa62ff1293c207ed430d97668)), refs [#629](https://github.com/eventsalsa/eventsalsa/issues/629)
* **snapshot:** enforce strict policy, store, migrate-gen CLI, and pgident contracts ([#670](https://github.com/eventsalsa/eventsalsa/issues/670)) ([12960ac](https://github.com/eventsalsa/eventsalsa/commit/12960acf901c53c13a58e4db28f26cb091adc4a5))

## [0.0.7](https://github.com/eventsalsa/eventsalsa/compare/snapshot/v0.0.6...snapshot/v0.0.7) (2026-12-25)


### Bug Fixes

* **snapshot:** avoid int64 overflow in GzipWithMaxBytes and EveryNEvents ([#468](https://github.com/eventsalsa/eventsalsa/issues/468)) ([72c966f](https://github.com/eventsalsa/eventsalsa/commit/72c966f9941026ec80475330c46b69add06cd2a6))
* **snapshot:** classify closed-tx, connection, and custom fatal errors as fatal ([#473](https://github.com/eventsalsa/eventsalsa/issues/473)) ([b237306](https://github.com/eventsalsa/eventsalsa/commit/b237306a40b2137131311ec3535eb1a8cf6c0c20))
* **snapshot:** clone Upcasters map and Transformers slice in NewRepository ([#437](https://github.com/eventsalsa/eventsalsa/issues/437)) ([d6ce286](https://github.com/eventsalsa/eventsalsa/commit/d6ce2868bbc63ca638145f1d667573fe5fff3181)), refs [#380](https://github.com/eventsalsa/eventsalsa/issues/380)
* **snapshot:** validate Put inputs, guard nils, and quote/create schemas in migrations ([#470](https://github.com/eventsalsa/eventsalsa/issues/470)) ([25ab87d](https://github.com/eventsalsa/eventsalsa/commit/25ab87d066fb8f71418b6a8784e2923ab1128d98))
* **snapshot:** validate schema/upcasters before restore and guard StreamVersion overflow ([#467](https://github.com/eventsalsa/eventsalsa/issues/467)) ([fc4e1ea](https://github.com/eventsalsa/eventsalsa/commit/fc4e1ea79674b20c79ca1e615ee301e3921218e7)), refs [#381](https://github.com/eventsalsa/eventsalsa/issues/381)

## [0.0.6](https://github.com/eventsalsa/eventsalsa/compare/snapshot/v0.0.5...snapshot/v0.0.6) (2026-12-22)


### Bug Fixes

* **snapshot:** remove semicolon from generated SQL migration comment ([#306](https://github.com/eventsalsa/eventsalsa/issues/306)) ([67c84ac](https://github.com/eventsalsa/eventsalsa/commit/67c84aca122670521da192855bf25eb9f54d616e))

## [0.0.5](https://github.com/eventsalsa/eventsalsa/compare/snapshot/v0.0.4...snapshot/v0.0.5) (2026-12-22)


### Bug Fixes

* **snapshot:** cap gzip decompression size to guard against G110 bombs ([#292](https://github.com/eventsalsa/eventsalsa/issues/292)) ([7fa5393](https://github.com/eventsalsa/eventsalsa/commit/7fa539330c54d55c4f11e978c4b92292bef1b385))

## [0.0.4](https://github.com/eventsalsa/eventsalsa/compare/snapshot/v0.0.3...snapshot/v0.0.4) (2026-12-18)


### ⚠ BREAKING CHANGES

* **snapshot,cqrs:** explicit tx/PayloadMeta snapshots and zero-ctx-tx cqrs/persistence/postgres ([#201](https://github.com/eventsalsa/eventsalsa/issues/201))

### Features

* **snapshot,cqrs:** explicit tx/PayloadMeta snapshots and zero-ctx-tx cqrs/persistence/postgres ([#201](https://github.com/eventsalsa/eventsalsa/issues/201)) ([f1003c5](https://github.com/eventsalsa/eventsalsa/commit/f1003c5b34f71b47b79c84714f8312c7a8f412bc))

## [0.0.3](https://github.com/eventsalsa/eventsalsa/compare/snapshot/v0.0.2...snapshot/v0.0.3) (2026-12-01)


### ⚠ BREAKING CHANGES

* **deps:** Exported UUID types in store (Event.EventID, PersistedEvent.EventID), consumer (Daemon.ID, DaemonStats.InstanceID, Observer.OnRebalance, postgres DAL types), and cqrs/persistence/postgres (EventRepositoryConfig.IDGen, TxEventRepositoryConfig.IDGen) now use Go 1.27 stdlib uuid.UUID instead of github.com/google/uuid.UUID.
* **consumer:** renames module eventsalsa.dev/projector to eventsalsa.dev/consumer, removes deprecated FilterStreamTypes/FilterEventTypes, renames Projection/BatchProjection to TxProjection/TxBatchProjection, updates Registry/Observer symbols, and changes default Postgres coordination tables to consumer_*.

### Bug Fixes

* **deps:** bump Wave 2 modules to Wave 1 releases and re-enable in release-please ([#65](https://github.com/eventsalsa/eventsalsa/issues/65)) ([89449d9](https://github.com/eventsalsa/eventsalsa/commit/89449d9c4bfda17aa2190546106a93f7093f97dc))


### Miscellaneous Chores

* **deps:** migrate from github.com/google/uuid to Go 1.27 stdlib uuid ([#62](https://github.com/eventsalsa/eventsalsa/issues/62)) ([58e4f0e](https://github.com/eventsalsa/eventsalsa/commit/58e4f0e98fe7e3a085fc8b39055a812e62b7959e)), closes [#55](https://github.com/eventsalsa/eventsalsa/issues/55)


### Code Refactoring

* **consumer:** rename projector to consumer and align handler APIs ([c5e2a7f](https://github.com/eventsalsa/eventsalsa/commit/c5e2a7f6d3a33ca6d0374d641833a42eeb9375d3))

## [0.0.2](https://github.com/eventsalsa/eventsalsa/compare/snapshot/v0.0.1...snapshot/v0.0.2) (2026-11-19)


### ⚠ BREAKING CHANGES

* **snapshot:** Module path changed from github.com/eventsalsa/snapshot to eventsalsa.dev/snapshot requiring eventsalsa.dev/store v0.3.0.

### Features

* **snapshot:** migrate to eventsalsa.dev/snapshot and sync store DDL ([ed7e1da](https://github.com/eventsalsa/eventsalsa/commit/ed7e1da43ce1923f2ba3d91b53de16a61e9d0844))

## 0.0.1 (2026-09-20)


### Features

* **ci:** align release-please with manifest mode ([db6bef3](https://github.com/eventsalsa/snapshot/commit/db6bef3a806b33af32fe4e442540931dd4d9f3c1))
* **config:** validate positive SchemaVersion in NewRepository ([#12](https://github.com/eventsalsa/snapshot/issues/12)) ([8fb8b3a](https://github.com/eventsalsa/snapshot/commit/8fb8b3a47676d38dc74cb5a0f33e4c5663b81502))
* **core:** add SaveAppended and sanitize infrastructure docs ([#16](https://github.com/eventsalsa/snapshot/issues/16)) ([0bd6db0](https://github.com/eventsalsa/snapshot/commit/0bd6db053a1473a8b54868ccff37a361bddf98e6))
* **core:** breaking refinements and eliminate SaveAppended ([#21](https://github.com/eventsalsa/snapshot/issues/21)) ([92981ca](https://github.com/eventsalsa/snapshot/commit/92981cab27aa99bc3310bb898334bdbe321d37e8))
* **core:** fallback to full stream replay on corrupt snapshot payload ([#14](https://github.com/eventsalsa/snapshot/issues/14)) ([78347c6](https://github.com/eventsalsa/snapshot/commit/78347c6c4ec34a730a2b81479d7e0a4fbb549ded))
* **core:** introduce Codec interface and default JSON codec ([#25](https://github.com/eventsalsa/snapshot/issues/25)) ([b098f04](https://github.com/eventsalsa/snapshot/commit/b098f04bca15ab383c18d35770d8145ef4990e9a))
* **core:** introduce PayloadTransformer transport seam and Gzip compression ([9aa8745](https://github.com/eventsalsa/snapshot/commit/9aa8745301e6f0952374846c44e33aba58d33a39))
* **core:** introduce PayloadTransformer transport seam and Gzip compression ([751c1c7](https://github.com/eventsalsa/snapshot/commit/751c1c7690e833e5dc239f07b53fa22feffd2baf))
* **core:** return unified Result[T] from Load with snapshot policy helpers ([#15](https://github.com/eventsalsa/snapshot/issues/15)) ([85b0cf1](https://github.com/eventsalsa/snapshot/commit/85b0cf1099aeb75e72e5a7f28409ea69d75d4deb))
* **postgres:** enforce monotonic version guard in snapshot upsert ([#13](https://github.com/eventsalsa/snapshot/issues/13)) ([18b1dde](https://github.com/eventsalsa/snapshot/commit/18b1ddeaa12780ca4669db2bf9352105f9ac8938))
* **snapshot:** introduce aggregate state snapshotting component ([5df40c9](https://github.com/eventsalsa/snapshot/commit/5df40c91c57cbb0f4bb75cb90460064285407d22))
* **store:** support compound pk and in-memory upcasters ([#18](https://github.com/eventsalsa/snapshot/issues/18)) ([773109a](https://github.com/eventsalsa/snapshot/commit/773109a954b63c0983f1aeb3ea90ef8be0975524))
* upgrade to eventsalsa/store:v0.1.0 and adopt stream terminology ([#9](https://github.com/eventsalsa/snapshot/issues/9)) ([c14dd20](https://github.com/eventsalsa/snapshot/commit/c14dd20d493de2fbfe5141b5611843751230fd65))
* validate stream head and boundaries during save and load ([#17](https://github.com/eventsalsa/snapshot/issues/17)) ([c6fe55f](https://github.com/eventsalsa/snapshot/commit/c6fe55f4796a27ec53fa248abd5d47298ef8eab5))


### Bug Fixes

* **ci,docs:** relocate vulnerability gate and update codec documentation ([#27](https://github.com/eventsalsa/snapshot/issues/27)) ([84a12ee](https://github.com/eventsalsa/snapshot/commit/84a12eed81873ae23b049d0135326be8b57ea69b))
* **deps:** bump the go-dependencies group across 1 directory with 2 updates ([#11](https://github.com/eventsalsa/snapshot/issues/11)) ([b1647c8](https://github.com/eventsalsa/snapshot/commit/b1647c8d797db82c1452b5e498302d32157c47bd))
* **deps:** bump the go-dependencies group with 3 updates ([#8](https://github.com/eventsalsa/snapshot/issues/8)) ([4de7b92](https://github.com/eventsalsa/snapshot/commit/4de7b9263dee0b39c4574299226b39d48d8cee37))
