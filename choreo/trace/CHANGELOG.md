# Changelog

## [0.0.12](https://github.com/eventsalsa/eventsalsa/compare/choreo/trace/v0.0.11...choreo/trace/v0.0.12) (2026-12-25)


### Bug Fixes

* **choreo/trace:** align ForMessageMetadata, inline FallbackParentID, and TxBuffer clock ([#484](https://github.com/eventsalsa/eventsalsa/issues/484)) ([ef12588](https://github.com/eventsalsa/eventsalsa/commit/ef125882957732969ca1ea596d1269b4bfcac5f0)), refs [#405](https://github.com/eventsalsa/eventsalsa/issues/405)
* **choreo/trace:** honor outcome classifier on RoundTrip and webhook HTTP errors ([#486](https://github.com/eventsalsa/eventsalsa/issues/486)) ([89033e3](https://github.com/eventsalsa/eventsalsa/commit/89033e30ef71a0442298e0b23e2544ca9a7edcda)), refs [#406](https://github.com/eventsalsa/eventsalsa/issues/406)
* **choreo/trace:** preserve succeeded policyKey binding on failed reactor redelivery ([#447](https://github.com/eventsalsa/eventsalsa/issues/447)) ([ba989e7](https://github.com/eventsalsa/eventsalsa/commit/ba989e7957cb6efb36edc8d0252e265ccb9382b8)), refs [#402](https://github.com/eventsalsa/eventsalsa/issues/402)

## [0.0.11](https://github.com/eventsalsa/eventsalsa/compare/choreo/trace/v0.0.10...choreo/trace/v0.0.11) (2026-12-22)


### Features

* **choreo/trace:** bind policy step for WithPolicy metadata lookup ([#307](https://github.com/eventsalsa/eventsalsa/issues/307)) ([e0c01f9](https://github.com/eventsalsa/eventsalsa/commit/e0c01f9e361f9990e643f03328cb72bfc15bd19a)), refs [#302](https://github.com/eventsalsa/eventsalsa/issues/302)

## [0.0.10](https://github.com/eventsalsa/eventsalsa/compare/choreo/trace/v0.0.9...choreo/trace/v0.0.10) (2026-12-22)


### Features

* **choreo/trace,cqrs/examples:** add WrapTxReactor and live outbox/encryption integration matrix ([#291](https://github.com/eventsalsa/eventsalsa/issues/291)) ([068d1c6](https://github.com/eventsalsa/eventsalsa/commit/068d1c61dbccfad997754d54131612a6d4e0b3c1))

## [0.0.9](https://github.com/eventsalsa/eventsalsa/compare/choreo/trace/v0.0.8...choreo/trace/v0.0.9) (2026-12-21)


### Features

* **choreo/trace,kit:** add WithEventStepID, TxBuffer, and test-only boundary docs ([#262](https://github.com/eventsalsa/eventsalsa/issues/262)) ([da2ad64](https://github.com/eventsalsa/eventsalsa/commit/da2ad64cbb1eb3310ff7461963bdc8f8f94f1000)), refs [#250](https://github.com/eventsalsa/eventsalsa/issues/250)


### Bug Fixes

* **choreo/trace:** bump eventsalsa.dev/choreo to v0.0.17 ([#261](https://github.com/eventsalsa/eventsalsa/issues/261)) ([787ad0c](https://github.com/eventsalsa/eventsalsa/commit/787ad0cecdfa44c0aa1fee0af6f66d8b0b5680d2)), refs [#252](https://github.com/eventsalsa/eventsalsa/issues/252)

## [0.0.8](https://github.com/eventsalsa/eventsalsa/compare/choreo/trace/v0.0.7...choreo/trace/v0.0.8) (2026-12-21)


### ⚠ BREAKING CHANGES

* **choreo,choreo/trace,choreo/editors:** Removes Step.PublicCommand, RawNode.PublicCommand, Node.PublicCommand (publicCommand JSON field), top-level actor/external declarations, command public/by/from modifiers, via on actor dispatches, and trace.WithPublicCommands(). Moves actor and external declarations inside context { ... } with dispatches.

### Features

* **choreo,choreo/trace,choreo/editors:** move actor/external dispatches into context, drop public/PublicCommand/WithPublicCommands ([#255](https://github.com/eventsalsa/eventsalsa/issues/255)) ([2af7886](https://github.com/eventsalsa/eventsalsa/commit/2af788607001a7dd3ec8db75a29543a0edb6666b))

## [0.0.7](https://github.com/eventsalsa/eventsalsa/compare/choreo/trace/v0.0.6...choreo/trace/v0.0.7) (2026-12-20)


### Bug Fixes

* **choreo,choreo/trace:** align lint/verify, prune spec branches, dedup diffs, and add inline proj opts ([#229](https://github.com/eventsalsa/eventsalsa/issues/229)) ([8a14487](https://github.com/eventsalsa/eventsalsa/commit/8a14487a8bb711b3ee09da2f13cddf4aea5826c9))

## [0.0.6](https://github.com/eventsalsa/eventsalsa/compare/choreo/trace/v0.0.5...choreo/trace/v0.0.6) (2026-12-17)


### Features

* **choreo,forge:** trace external HTTP/webhooks and update Tactical/Implementation guides ([#183](https://github.com/eventsalsa/eventsalsa/issues/183)) ([6712f49](https://github.com/eventsalsa/eventsalsa/commit/6712f494ac1a8c0012af85d5c4c9c5b6736e551b)), refs [#95](https://github.com/eventsalsa/eventsalsa/issues/95)

## [0.0.5](https://github.com/eventsalsa/eventsalsa/compare/choreo/trace/v0.0.4...choreo/trace/v0.0.5) (2026-12-17)


### Bug Fixes

* **choreo:** allow deprecated contract tombstones and add routed trace middleware ([#180](https://github.com/eventsalsa/eventsalsa/issues/180)) ([b6dfd61](https://github.com/eventsalsa/eventsalsa/commit/b6dfd61f2ce0498f869f2f135afd7c785a805859)), refs [#156](https://github.com/eventsalsa/eventsalsa/issues/156)

## [0.0.4](https://github.com/eventsalsa/eventsalsa/compare/choreo/trace/v0.0.3...choreo/trace/v0.0.4) (2026-12-17)


### Bug Fixes

* **choreo:** strip volatile metadata in diff, support CLI help, and match projection read models ([#172](https://github.com/eventsalsa/eventsalsa/issues/172)) ([6c89d46](https://github.com/eventsalsa/eventsalsa/commit/6c89d465851cc59e499176503e5c6751d08949d1)), refs [#168](https://github.com/eventsalsa/eventsalsa/issues/168)

## [0.0.3](https://github.com/eventsalsa/eventsalsa/compare/choreo/trace/v0.0.2...choreo/trace/v0.0.3) (2026-12-16)


### Bug Fixes

* **choreo/trace:** require choreo v0.0.8 for direct policy tracing ([#166](https://github.com/eventsalsa/eventsalsa/issues/166)) ([f2240b9](https://github.com/eventsalsa/eventsalsa/commit/f2240b9e422c81ef3c6eddf8b7ca016d5debb03c))

## [0.0.2](https://github.com/eventsalsa/eventsalsa/compare/choreo/trace/v0.0.1...choreo/trace/v0.0.2) (2026-12-15)


### Bug Fixes

* **choreo/spec:** preserve fmt comments/projection props and verify dual-mode commands ([#137](https://github.com/eventsalsa/eventsalsa/issues/137)) ([903865b](https://github.com/eventsalsa/eventsalsa/commit/903865b0747f2bcd5b6719f751b4912b317d266e))

## 0.0.1 (2026-12-14)


### Features

* **choreo:** add choreography visualization, PR diff tooling, trace wrappers, example, and docs ([#77](https://github.com/eventsalsa/eventsalsa/issues/77)) ([0016318](https://github.com/eventsalsa/eventsalsa/commit/0016318563d6912fd6db41b23fcd59a2f1acb2c0))
* **choreo:** add Event Storming actor support across DSL, trace, diff, LSP, viewer, and example ([#105](https://github.com/eventsalsa/eventsalsa/issues/105)) ([6378cc2](https://github.com/eventsalsa/eventsalsa/commit/6378cc2ee80b6cfa0af60f9e8768285557759002))
* **choreo:** distinguish read-model Projectors from side-effecting Reactors ([#94](https://github.com/eventsalsa/eventsalsa/issues/94)) ([#109](https://github.com/eventsalsa/eventsalsa/issues/109)) ([4a1d153](https://github.com/eventsalsa/eventsalsa/commit/4a1d1530dc3c0490f07a41e06cf8d2fc8b611397))


### Bug Fixes

* **cqrs:** return command errors by default instead of masking rejections ([#73](https://github.com/eventsalsa/eventsalsa/issues/73)) ([#108](https://github.com/eventsalsa/eventsalsa/issues/108)) ([3f105fc](https://github.com/eventsalsa/eventsalsa/commit/3f105fc6191d6fc63a374c1403e941ba5d8c8cee))
* **deps:** pin published choreo, cqrs, and consumer modules in choreo/trace ([#120](https://github.com/eventsalsa/eventsalsa/issues/120)) ([04e9ccf](https://github.com/eventsalsa/eventsalsa/commit/04e9ccf9a56c7a8d56725609c2bb571b9ebbf741)), closes [#106](https://github.com/eventsalsa/eventsalsa/issues/106)
