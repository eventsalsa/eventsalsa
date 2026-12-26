# Changelog

## [0.0.15](https://github.com/eventsalsa/eventsalsa/compare/choreo/trace/v0.0.14...choreo/trace/v0.0.15) (2026-12-26)


### Features

* **choreo/trace:** add ObserveAdapter-backed state helpers and contract/policy tracing ([#730](https://github.com/eventsalsa/eventsalsa/issues/730)) ([882eb31](https://github.com/eventsalsa/eventsalsa/commit/882eb3146f6354129fe7316ad96deb8fe1406351))

## [0.0.14](https://github.com/eventsalsa/eventsalsa/compare/choreo/trace/v0.0.13...choreo/trace/v0.0.14) (2026-12-26)


### Bug Fixes

* **deps:** bump downstream module go.mod pins to latest releases ([#691](https://github.com/eventsalsa/eventsalsa/issues/691)) ([e91a420](https://github.com/eventsalsa/eventsalsa/commit/e91a42040b34a96f83edf97ae9c875257f33db36))

## [0.0.13](https://github.com/eventsalsa/eventsalsa/compare/choreo/trace/v0.0.12...choreo/trace/v0.0.13) (2026-12-25)


### ⚠ BREAKING CHANGES

* **cqrs:** remove WithMaskRejections and make snapshot save errors fail loudly by default ([#667](https://github.com/eventsalsa/eventsalsa/issues/667))
* **consumer:** fail loudly on invalid config, strategies, dispatchers, and missing checkpoints ([#668](https://github.com/eventsalsa/eventsalsa/issues/668))
* **choreo:** replace scenario flow/reaches with minimal step syntax, mandatory initiators, and downstream failures ([#555](https://github.com/eventsalsa/eventsalsa/issues/555))

### Features

* **choreo:** replace scenario flow/reaches with minimal step syntax, mandatory initiators, and downstream failures ([#555](https://github.com/eventsalsa/eventsalsa/issues/555)) ([562f70a](https://github.com/eventsalsa/eventsalsa/commit/562f70aa542938fbee0312bbdb70bf1e5aa6d1a1))


### Bug Fixes

* **choreo/trace:** align batch projection panic, metadata, and context handling ([b1f3fac](https://github.com/eventsalsa/eventsalsa/commit/b1f3fac5aa31ec31dee54d3298c82025f2a07c1f)), refs [#517](https://github.com/eventsalsa/eventsalsa/issues/517)
* **choreo/trace:** bind evtKey in RunEventEmission and align TxBuffer documentation ([0c5c5a3](https://github.com/eventsalsa/eventsalsa/commit/0c5c5a33a9a4ccd6ee0abae14eaa90f8cd56fd46)), refs [#521](https://github.com/eventsalsa/eventsalsa/issues/521)
* **choreo/trace:** buffer transactional wrapper recording until DB Commit ([331b4d7](https://github.com/eventsalsa/eventsalsa/commit/331b4d7b535ad58fd81719e3823243e62e68e3f6))
* **choreo/trace:** derive event parent and trace ID strictly from persisted event fields ([37b6dc0](https://github.com/eventsalsa/eventsalsa/commit/37b6dc06931118a712152c288a69b384c2ee2e61)), refs [#518](https://github.com/eventsalsa/eventsalsa/issues/518)
* **choreo/trace:** fail outbound HTTP 4xx by default and preserve transport errors in classifiers ([70211fb](https://github.com/eventsalsa/eventsalsa/commit/70211fb2b73ff751b72fa1621d35639f45bdda58))
* **choreo/trace:** forward events verbatim in EventStoreWrapper.Append ([#536](https://github.com/eventsalsa/eventsalsa/issues/536)) ([e59ab86](https://github.com/eventsalsa/eventsalsa/commit/e59ab8620b2932b753ad1e7697fbbde23c4ca0d4))
* **choreo/trace:** prefer obs.TraceID and stop synthesizing TraceID in CommandMiddleware ([16d05cc](https://github.com/eventsalsa/eventsalsa/commit/16d05cc531bf62ed19c9957afa76419ef3afd544))
* **choreo/trace:** prefer wire TraceID over cache and reject silent WithPolicy fallbacks ([6a7f09b](https://github.com/eventsalsa/eventsalsa/commit/6a7f09b904b322ee638009d401eef56787c67061)), refs [#515](https://github.com/eventsalsa/eventsalsa/issues/515)
* **choreo/trace:** preserve first succeeded policyKey binding across duplicate redeliveries ([fac58c5](https://github.com/eventsalsa/eventsalsa/commit/fac58c59ccf797948b4451427dbe033cd13fe8ee)), refs [#516](https://github.com/eventsalsa/eventsalsa/issues/516)
* **choreo/trace:** remove silent bc prefix rewriting on inline projections ([7f3bcfa](https://github.com/eventsalsa/eventsalsa/commit/7f3bcfa29cf533693f982e87a706194bc97b42db)), refs [#519](https://github.com/eventsalsa/eventsalsa/issues/519)
* **choreo/trace:** return inner directly from WrapEventStore on nil rec or inner ([501b13d](https://github.com/eventsalsa/eventsalsa/commit/501b13db1f47e9bab5ec0469eb73964af1ceaff5)), refs [#520](https://github.com/eventsalsa/eventsalsa/issues/520)
* **choreo/trace:** tighten resolveContextForCommand and guard actorExtractor on downstream commands ([eac221b](https://github.com/eventsalsa/eventsalsa/commit/eac221bf255251764f64d7579d367cd0b09784ba))
* **choreo:** enforce strict options and explicit projection/reactor wrappers ([#678](https://github.com/eventsalsa/eventsalsa/issues/678)) ([644a345](https://github.com/eventsalsa/eventsalsa/commit/644a3459066eafc3a2b2af75ac36eca2e2339120)), refs [#609](https://github.com/eventsalsa/eventsalsa/issues/609) [#610](https://github.com/eventsalsa/eventsalsa/issues/610)
* **choreo:** enforce strict validation and determinism across choreo ([#683](https://github.com/eventsalsa/eventsalsa/issues/683)) ([3fab4c8](https://github.com/eventsalsa/eventsalsa/commit/3fab4c839a5b6ecd590230639539c44937473d7e))
* **choreo:** make retry pruning opt-in and tighten grouping and preservation rules ([#537](https://github.com/eventsalsa/eventsalsa/issues/537)) ([2ab4c64](https://github.com/eventsalsa/eventsalsa/commit/2ab4c640ddc4e111fdcf0baba940d2827e6b2375))
* **consumer:** fail loudly on invalid config, strategies, dispatchers, and missing checkpoints ([#668](https://github.com/eventsalsa/eventsalsa/issues/668)) ([b2f6bf6](https://github.com/eventsalsa/eventsalsa/commit/b2f6bf6035eed3b39e34f8b4fd3701c22e90ae61))
* **cqrs:** enforce strict IDs, retry config, event versions, causation, and envelope encryption ([#676](https://github.com/eventsalsa/eventsalsa/issues/676)) ([3f68c76](https://github.com/eventsalsa/eventsalsa/commit/3f68c76ac919c2a6c55317b5a07c5ad634f4cba2))
* **cqrs:** remove WithMaskRejections and make snapshot save errors fail loudly by default ([#667](https://github.com/eventsalsa/eventsalsa/issues/667)) ([72141be](https://github.com/eventsalsa/eventsalsa/commit/72141be43a3c2f5fa88e88e6dc21de09e1cfbde4))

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
