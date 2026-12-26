# Changelog

## [0.0.8](https://github.com/eventsalsa/eventsalsa/compare/cqrs/v0.0.7...cqrs/v0.0.8) (2026-12-26)


### Bug Fixes

* **cqrs:** replace WithErrorClassifier with ErrorClassifierMiddleware ([#727](https://github.com/eventsalsa/eventsalsa/issues/727)) ([3989981](https://github.com/eventsalsa/eventsalsa/commit/3989981bc9331fadf5f97432bc6a6ec474b4d8c8))

## [0.0.7](https://github.com/eventsalsa/eventsalsa/compare/cqrs/v0.0.6...cqrs/v0.0.7) (2026-12-25)


### ⚠ BREAKING CHANGES

* **cqrs:** remove WithMaskRejections and make snapshot save errors fail loudly by default ([#667](https://github.com/eventsalsa/eventsalsa/issues/667))

### Bug Fixes

* **cqrs:** enforce strict IDs, retry config, event versions, causation, and envelope encryption ([#676](https://github.com/eventsalsa/eventsalsa/issues/676)) ([3f68c76](https://github.com/eventsalsa/eventsalsa/commit/3f68c76ac919c2a6c55317b5a07c5ad634f4cba2))
* **cqrs:** enforce strict tx options, chain, scope, and cleanup ([#680](https://github.com/eventsalsa/eventsalsa/issues/680)) ([dcf0b72](https://github.com/eventsalsa/eventsalsa/commit/dcf0b72bab4653f7d6e0d468b112314b0864222d)), refs [#642](https://github.com/eventsalsa/eventsalsa/issues/642) [#643](https://github.com/eventsalsa/eventsalsa/issues/643) [#644](https://github.com/eventsalsa/eventsalsa/issues/644) [#645](https://github.com/eventsalsa/eventsalsa/issues/645)
* **cqrs:** remove WithMaskRejections and make snapshot save errors fail loudly by default ([#667](https://github.com/eventsalsa/eventsalsa/issues/667)) ([72141be](https://github.com/eventsalsa/eventsalsa/commit/72141be43a3c2f5fa88e88e6dc21de09e1cfbde4))

## [0.0.6](https://github.com/eventsalsa/eventsalsa/compare/cqrs/v0.0.5...cqrs/v0.0.6) (2026-12-25)


### Bug Fixes

* **cqrs:** classify error when middleware replaces a failed handler error ([#474](https://github.com/eventsalsa/eventsalsa/issues/474)) ([cabc8d9](https://github.com/eventsalsa/eventsalsa/commit/cabc8d92653f34eb26ae99f854359f19ba00a43d))
* **cqrs:** prevent signed int64 overflow panic in RetryMiddleware jitteredDelay ([#439](https://github.com/eventsalsa/eventsalsa/issues/439)) ([dfd6dd4](https://github.com/eventsalsa/eventsalsa/commit/dfd6dd4fd7b514071c0ca7fbe02a5cdc037d9e4f)), refs [#385](https://github.com/eventsalsa/eventsalsa/issues/385)
* **cqrs:** reject untyped nil query results for non-nillable return types ([#472](https://github.com/eventsalsa/eventsalsa/issues/472)) ([eecbdea](https://github.com/eventsalsa/eventsalsa/commit/eecbdead8e4dfaf00e1dee9da9bb1834a35f625c)), refs [#387](https://github.com/eventsalsa/eventsalsa/issues/387)

## [0.0.5](https://github.com/eventsalsa/eventsalsa/compare/cqrs/v0.0.4...cqrs/v0.0.5) (2026-12-22)


### Features

* **cqrs/messaging:** add metadata envelope typology and canonical BuildAAD ([#286](https://github.com/eventsalsa/eventsalsa/issues/286)) ([a6002f9](https://github.com/eventsalsa/eventsalsa/commit/a6002f9f63c3f9cf848f33575966baf1265fcd6d))

## [0.0.4](https://github.com/eventsalsa/eventsalsa/compare/cqrs/v0.0.3...cqrs/v0.0.4) (2026-12-17)


### Features

* **cqrs,forge:** add optional command/query isolation guard middlewares ([#176](https://github.com/eventsalsa/eventsalsa/issues/176)) ([512bc78](https://github.com/eventsalsa/eventsalsa/commit/512bc78b41270d9e8a9b28341804fd04bbefb65c))


### Bug Fixes

* **cqrs:** classify handler errors before command middlewares run ([#171](https://github.com/eventsalsa/eventsalsa/issues/171)) ([a8c48d8](https://github.com/eventsalsa/eventsalsa/commit/a8c48d84db21c58b5cbd5b8ff11c613edaf85544)), refs [#168](https://github.com/eventsalsa/eventsalsa/issues/168)

## [0.0.3](https://github.com/eventsalsa/eventsalsa/compare/cqrs/v0.0.2...cqrs/v0.0.3) (2026-12-14)


### Bug Fixes

* **cqrs:** return command errors by default instead of masking rejections ([#73](https://github.com/eventsalsa/eventsalsa/issues/73)) ([#108](https://github.com/eventsalsa/eventsalsa/issues/108)) ([3f105fc](https://github.com/eventsalsa/eventsalsa/commit/3f105fc6191d6fc63a374c1403e941ba5d8c8cee))

## [0.0.2](https://github.com/eventsalsa/eventsalsa/compare/cqrs/v0.0.1...cqrs/v0.0.2) (2026-12-01)


### ⚠ BREAKING CHANGES

* **deps:** Exported UUID types in store (Event.EventID, PersistedEvent.EventID), consumer (Daemon.ID, DaemonStats.InstanceID, Observer.OnRebalance, postgres DAL types), and cqrs/persistence/postgres (EventRepositoryConfig.IDGen, TxEventRepositoryConfig.IDGen) now use Go 1.27 stdlib uuid.UUID instead of github.com/google/uuid.UUID.
* **consumer:** renames module eventsalsa.dev/projector to eventsalsa.dev/consumer, removes deprecated FilterStreamTypes/FilterEventTypes, renames Projection/BatchProjection to TxProjection/TxBatchProjection, updates Registry/Observer symbols, and changes default Postgres coordination tables to consumer_*.

### Miscellaneous Chores

* **deps:** migrate from github.com/google/uuid to Go 1.27 stdlib uuid ([#62](https://github.com/eventsalsa/eventsalsa/issues/62)) ([58e4f0e](https://github.com/eventsalsa/eventsalsa/commit/58e4f0e98fe7e3a085fc8b39055a812e62b7959e)), closes [#55](https://github.com/eventsalsa/eventsalsa/issues/55)


### Code Refactoring

* **consumer:** rename projector to consumer and align handler APIs ([c5e2a7f](https://github.com/eventsalsa/eventsalsa/commit/c5e2a7f6d3a33ca6d0374d641833a42eeb9375d3))

## 0.0.1 (2026-11-28)


### Features

* **cqrs:** add transport-free cqrs module, spectest, docs, and CI wiring ([#28](https://github.com/eventsalsa/eventsalsa/issues/28)) ([c3d650d](https://github.com/eventsalsa/eventsalsa/commit/c3d650dbe23ce6635f825c5c2a530fef942fab65))
* **spectest:** extract spectest into standalone root module ([#37](https://github.com/eventsalsa/eventsalsa/issues/37)) ([7aa58d7](https://github.com/eventsalsa/eventsalsa/commit/7aa58d72dd1a961e1ea0fd13ce670e89f9a9c233))
