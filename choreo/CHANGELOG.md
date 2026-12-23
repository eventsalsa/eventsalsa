# Changelog

## [0.0.24](https://github.com/eventsalsa/eventsalsa/compare/choreo/v0.0.23...choreo/v0.0.24) (2026-12-23)


### Bug Fixes

* **choreo,kit:** clarify choreo check -diff usage vs choreo diff -base ([#344](https://github.com/eventsalsa/eventsalsa/issues/344)) ([b49a30f](https://github.com/eventsalsa/eventsalsa/commit/b49a30f967dd2fba4ef70a4dd53ea424b801b8fd)), refs [#335](https://github.com/eventsalsa/eventsalsa/issues/335)

## [0.0.23](https://github.com/eventsalsa/eventsalsa/compare/choreo/v0.0.22...choreo/v0.0.23) (2026-12-23)


### Features

* **choreo/viewer:** unify standalone and MCP viewer on floating-drawer layout ([#324](https://github.com/eventsalsa/eventsalsa/issues/324)) ([2fda2ae](https://github.com/eventsalsa/eventsalsa/commit/2fda2ae51c202b7dade47934ff3f3cfa06f74e0a))

## [0.0.22](https://github.com/eventsalsa/eventsalsa/compare/choreo/v0.0.21...choreo/v0.0.22) (2026-12-23)


### Bug Fixes

* **choreo/viewer:** show policy when guard on hover and inspector panel ([#322](https://github.com/eventsalsa/eventsalsa/issues/322)) ([dd0f28c](https://github.com/eventsalsa/eventsalsa/commit/dd0f28cc921cf15b5995eca09ae3fc21cc221acf))

## [0.0.21](https://github.com/eventsalsa/eventsalsa/compare/choreo/v0.0.20...choreo/v0.0.21) (2026-12-23)


### Features

* **choreo/editors:** bump Zed grammar rev and highlight policy when keyword ([#321](https://github.com/eventsalsa/eventsalsa/issues/321)) ([c2da428](https://github.com/eventsalsa/eventsalsa/commit/c2da428f0e44f22c7ca1eea66499c0eba4e2ea1c))
* **choreo/editors:** parse policy when guards in tree-sitter-choreo ([#317](https://github.com/eventsalsa/eventsalsa/issues/317)) ([323edce](https://github.com/eventsalsa/eventsalsa/commit/323edce9218bcb2b2d3c85d560a443728b05cea7))
* **choreo:** add declarative when guards on policy rules ([#318](https://github.com/eventsalsa/eventsalsa/issues/318)) ([e652869](https://github.com/eventsalsa/eventsalsa/commit/e652869052f8f1e67ee1b9ef74f5d602e6df3042))


### Bug Fixes

* **choreo/mcp:** preserve aggregate metadata in MCP App viewer payload ([#319](https://github.com/eventsalsa/eventsalsa/issues/319)) ([7d024b2](https://github.com/eventsalsa/eventsalsa/commit/7d024b2dce227a489fd730ec1f016a25a7936ae0))
* promote viewer.Payload with shared BuildSnapshotPayload() and NewAggregateLookup() helpers so CLI render and MCP choreo_render share the single canonical payload definition. Embed viewer.Payload inside mcp.renderResult, reuse viewer.NewAggregateLookup(spec.AggregateOwnership(ws)) in both CLI and MCP, and forward object-valued sc.aggregates through mcp_app_bridge.js. viewer.html is untouched. ([7d024b2](https://github.com/eventsalsa/eventsalsa/commit/7d024b2dce227a489fd730ec1f016a25a7936ae0))

## [0.0.20](https://github.com/eventsalsa/eventsalsa/compare/choreo/v0.0.19...choreo/v0.0.20) (2026-12-23)


### Features

* **choreo/mcp:** negotiate Antigravity aux_pane and global MCP App entrypoints ([#314](https://github.com/eventsalsa/eventsalsa/issues/314)) ([49f1044](https://github.com/eventsalsa/eventsalsa/commit/49f1044eb888d1fec525c0439141152f4442a312)), refs [#311](https://github.com/eventsalsa/eventsalsa/issues/311)


### Bug Fixes

* **choreo,kit:** prefer MCP choreo_render over CLI and publish server instructions ([#313](https://github.com/eventsalsa/eventsalsa/issues/313)) ([63ba8b1](https://github.com/eventsalsa/eventsalsa/commit/63ba8b1e3c1f9c774daa1a7bb676c7543a74d454)), refs [#311](https://github.com/eventsalsa/eventsalsa/issues/311)

## [0.0.19](https://github.com/eventsalsa/eventsalsa/compare/choreo/v0.0.18...choreo/v0.0.19) (2026-12-22)


### Features

* **choreo,choreo/viewer:** render aggregate sticky badges and toggleable stickies ([#294](https://github.com/eventsalsa/eventsalsa/issues/294)) ([3d5bbe8](https://github.com/eventsalsa/eventsalsa/commit/3d5bbe89af7a012839b80bbbfdea6673d93ba896))


### Bug Fixes

* **choreo/diff:** normalize versioned boundary names and dedupe markdown bullets ([#290](https://github.com/eventsalsa/eventsalsa/issues/290)) ([997eee2](https://github.com/eventsalsa/eventsalsa/commit/997eee2b9de376f9432f3bc95ee6be8533ea4c61)), refs [#274](https://github.com/eventsalsa/eventsalsa/issues/274)

## [0.0.18](https://github.com/eventsalsa/eventsalsa/compare/choreo/v0.0.17...choreo/v0.0.18) (2026-12-21)


### Bug Fixes

* **choreo/diff:** match unchanged downstream subgraphs across contract version bumps ([#263](https://github.com/eventsalsa/eventsalsa/issues/263)) ([a986bd5](https://github.com/eventsalsa/eventsalsa/commit/a986bd5e911be9a15da78a081bd99b8e02bb630b)), refs [#250](https://github.com/eventsalsa/eventsalsa/issues/250)

## [0.0.17](https://github.com/eventsalsa/eventsalsa/compare/choreo/v0.0.16...choreo/v0.0.17) (2026-12-21)


### ⚠ BREAKING CHANGES

* **choreo,choreo/trace,choreo/editors:** Removes Step.PublicCommand, RawNode.PublicCommand, Node.PublicCommand (publicCommand JSON field), top-level actor/external declarations, command public/by/from modifiers, via on actor dispatches, and trace.WithPublicCommands(). Moves actor and external declarations inside context { ... } with dispatches.

### Features

* **choreo,choreo/trace,choreo/editors:** move actor/external dispatches into context, drop public/PublicCommand/WithPublicCommands ([#255](https://github.com/eventsalsa/eventsalsa/issues/255)) ([2af7886](https://github.com/eventsalsa/eventsalsa/commit/2af788607001a7dd3ec8db75a29543a0edb6666b))

## [0.0.16](https://github.com/eventsalsa/eventsalsa/compare/choreo/v0.0.15...choreo/v0.0.16) (2026-12-21)


### Features

* **choreo/editors:** add noop outcome to tree-sitter-choreo grammar ([#244](https://github.com/eventsalsa/eventsalsa/issues/244)) ([84c3d27](https://github.com/eventsalsa/eventsalsa/commit/84c3d276e69a7cd225ab0fc7539ea57e7392faa5))


### Bug Fixes

* **choreo,choreo/spec:** fix sibling noop verify, volatile sort, and redundant projects ([#236](https://github.com/eventsalsa/eventsalsa/issues/236)) ([f1027eb](https://github.com/eventsalsa/eventsalsa/commit/f1027ebd5ea41a20a63d4a0db21abf6267354e57)), refs [#232](https://github.com/eventsalsa/eventsalsa/issues/232)

## [0.0.15](https://github.com/eventsalsa/eventsalsa/compare/choreo/v0.0.14...choreo/v0.0.15) (2026-12-20)


### Features

* **choreo,kit:** enforce spec-to-trace zero-diff parity and add -&gt; noop outcome ([#230](https://github.com/eventsalsa/eventsalsa/issues/230)) ([d9e06e0](https://github.com/eventsalsa/eventsalsa/commit/d9e06e0bd3f7e70e5d0a90b850c8f19fcb57318c))


### Bug Fixes

* **choreo,choreo/trace:** align lint/verify, prune spec branches, dedup diffs, and add inline proj opts ([#229](https://github.com/eventsalsa/eventsalsa/issues/229)) ([8a14487](https://github.com/eventsalsa/eventsalsa/commit/8a14487a8bb711b3ee09da2f13cddf4aea5826c9))

## [0.0.14](https://github.com/eventsalsa/eventsalsa/compare/choreo/v0.0.13...choreo/v0.0.14) (2026-12-20)


### Features

* **choreo:** add pure-stdlib local stdio MCP server and viewer app shell ([#223](https://github.com/eventsalsa/eventsalsa/issues/223)) ([ec104c4](https://github.com/eventsalsa/eventsalsa/commit/ec104c48f9df8ab8131e6fc1d6492bf541e93e88))


### Bug Fixes

* **choreo:** comply with SEP-1865 MCP Apps initialize, resize, ping, and teardown ([#225](https://github.com/eventsalsa/eventsalsa/issues/225)) ([1d5cfa8](https://github.com/eventsalsa/eventsalsa/commit/1d5cfa8785363f2947a10862cbd80cd0ce1b9aec)), refs [#223](https://github.com/eventsalsa/eventsalsa/issues/223)

## [0.0.13](https://github.com/eventsalsa/eventsalsa/compare/choreo/v0.0.12...choreo/v0.0.13) (2026-12-18)


### Features

* **choreo/zed:** bump grammar rev and add [@encrypt](https://github.com/encrypt) highlights ([#208](https://github.com/eventsalsa/eventsalsa/issues/208)) ([2d2932b](https://github.com/eventsalsa/eventsalsa/commit/2d2932b6556c6e519ff6585f452a5f1015123f95))

## [0.0.12](https://github.com/eventsalsa/eventsalsa/compare/choreo/v0.0.11...choreo/v0.0.12) (2026-12-18)


### Features

* **choreo:** add unified [@encrypt](https://github.com/encrypt)(erasable|rotatable) DSL, lint, LSP, and editor support ([#202](https://github.com/eventsalsa/eventsalsa/issues/202)) ([09bcd7b](https://github.com/eventsalsa/eventsalsa/commit/09bcd7b1ce82db9c9e4cfa0c1404a4424b69d3a0))

## [0.0.11](https://github.com/eventsalsa/eventsalsa/compare/choreo/v0.0.10...choreo/v0.0.11) (2026-12-17)


### Features

* **choreo,forge:** trace external HTTP/webhooks and update Tactical/Implementation guides ([#183](https://github.com/eventsalsa/eventsalsa/issues/183)) ([6712f49](https://github.com/eventsalsa/eventsalsa/commit/6712f494ac1a8c0012af85d5c4c9c5b6736e551b)), refs [#95](https://github.com/eventsalsa/eventsalsa/issues/95)

## [0.0.10](https://github.com/eventsalsa/eventsalsa/compare/choreo/v0.0.9...choreo/v0.0.10) (2026-12-17)


### Features

* **choreo:** add Event Storming stickies viewer themes and standalone actor nodes ([#178](https://github.com/eventsalsa/eventsalsa/issues/178)) ([e3d9865](https://github.com/eventsalsa/eventsalsa/commit/e3d98658033ff3deec4c1c28c23c118ed1c8d59e)), refs [#102](https://github.com/eventsalsa/eventsalsa/issues/102)
* **choreo:** model external systems as Event Storming pink stickies ([#182](https://github.com/eventsalsa/eventsalsa/issues/182)) ([07d1fda](https://github.com/eventsalsa/eventsalsa/commit/07d1fda96a236b9bdf8567451ef4224eb204c86f)), refs [#95](https://github.com/eventsalsa/eventsalsa/issues/95)


### Bug Fixes

* **choreo:** allow deprecated contract tombstones and add routed trace middleware ([#180](https://github.com/eventsalsa/eventsalsa/issues/180)) ([b6dfd61](https://github.com/eventsalsa/eventsalsa/commit/b6dfd61f2ce0498f869f2f135afd7c785a805859)), refs [#156](https://github.com/eventsalsa/eventsalsa/issues/156)

## [0.0.9](https://github.com/eventsalsa/eventsalsa/compare/choreo/v0.0.8...choreo/v0.0.9) (2026-12-17)


### Bug Fixes

* **choreo:** strip volatile metadata in diff, support CLI help, and match projection read models ([#172](https://github.com/eventsalsa/eventsalsa/issues/172)) ([6c89d46](https://github.com/eventsalsa/eventsalsa/commit/6c89d465851cc59e499176503e5c6751d08949d1)), refs [#168](https://github.com/eventsalsa/eventsalsa/issues/168)

## [0.0.8](https://github.com/eventsalsa/eventsalsa/compare/choreo/v0.0.7...choreo/v0.0.8) (2026-12-15)


### Features

* **release:** publish choreo and forge CLI binaries via GoReleaser v2 ([#150](https://github.com/eventsalsa/eventsalsa/issues/150)) ([9725926](https://github.com/eventsalsa/eventsalsa/commit/9725926dc3b7ff2a24efdc636343b96d33082163))

## [0.0.7](https://github.com/eventsalsa/eventsalsa/compare/choreo/v0.0.6...choreo/v0.0.7) (2026-12-15)


### Bug Fixes

* **choreo/spec:** preserve fmt comments/projection props and verify dual-mode commands ([#137](https://github.com/eventsalsa/eventsalsa/issues/137)) ([903865b](https://github.com/eventsalsa/eventsalsa/commit/903865b0747f2bcd5b6719f751b4912b317d266e))
* **choreo/viewer:** use pink sticky palette for Reactors ([#139](https://github.com/eventsalsa/eventsalsa/issues/139)) ([86bd902](https://github.com/eventsalsa/eventsalsa/commit/86bd902e1c3663ef537f2a3716353f236fd14593))
* **choreo/zed:** sync grammar rev to 4aef976 and enforce editor checks in CI ([#136](https://github.com/eventsalsa/eventsalsa/issues/136)) ([5e0aef1](https://github.com/eventsalsa/eventsalsa/commit/5e0aef1d26e53e023ba5afedc35a89715acee8cd))

## [0.0.6](https://github.com/eventsalsa/eventsalsa/compare/choreo/v0.0.5...choreo/v0.0.6) (2026-12-14)


### Features

* **choreo:** support collection and optional field types in spec, lint, lsp, and editors ([#133](https://github.com/eventsalsa/eventsalsa/issues/133)) ([4aef976](https://github.com/eventsalsa/eventsalsa/commit/4aef97623e9295e9d77bf1009ad523a4678e4cac))

## [0.0.5](https://github.com/eventsalsa/eventsalsa/compare/choreo/v0.0.4...choreo/v0.0.5) (2026-12-14)


### Bug Fixes

* **choreo/lsp:** scope workspace discovery and skip nested git/grammar dirs ([#127](https://github.com/eventsalsa/eventsalsa/issues/127)) ([6e06b81](https://github.com/eventsalsa/eventsalsa/commit/6e06b815af9b7f4a4ff8acbffe69801b1890623a))

## [0.0.4](https://github.com/eventsalsa/eventsalsa/compare/choreo/v0.0.3...choreo/v0.0.4) (2026-12-14)


### Bug Fixes

* **choreo/zed:** bump grammar rev to match reactor syntax ([#122](https://github.com/eventsalsa/eventsalsa/issues/122)) ([9594773](https://github.com/eventsalsa/eventsalsa/commit/9594773d90609be322d4e36c551a81c96e15905e)), closes [#109](https://github.com/eventsalsa/eventsalsa/issues/109)

## [0.0.3](https://github.com/eventsalsa/eventsalsa/compare/choreo/v0.0.2...choreo/v0.0.3) (2026-12-14)


### Features

* **choreo:** add Event Storming actor support across DSL, trace, diff, LSP, viewer, and example ([#105](https://github.com/eventsalsa/eventsalsa/issues/105)) ([6378cc2](https://github.com/eventsalsa/eventsalsa/commit/6378cc2ee80b6cfa0af60f9e8768285557759002))
* **choreo:** distinguish read-model Projectors from side-effecting Reactors ([#94](https://github.com/eventsalsa/eventsalsa/issues/94)) ([#109](https://github.com/eventsalsa/eventsalsa/issues/109)) ([4a1d153](https://github.com/eventsalsa/eventsalsa/commit/4a1d1530dc3c0490f07a41e06cf8d2fc8b611397))
* **forge,choreo,docs:** document and highlight Event Storming actors ([#107](https://github.com/eventsalsa/eventsalsa/issues/107)) ([e24bde2](https://github.com/eventsalsa/eventsalsa/commit/e24bde20eb45f638cd954f5ca9fc40b28134b052)), closes [#93](https://github.com/eventsalsa/eventsalsa/issues/93)

## [0.0.2](https://github.com/eventsalsa/eventsalsa/compare/choreo/v0.0.1...choreo/v0.0.2) (2026-12-12)


### Features

* **choreo:** add .choreo specification DSL, linter, and trace conformance verifier ([#86](https://github.com/eventsalsa/eventsalsa/issues/86)) ([a0c3573](https://github.com/eventsalsa/eventsalsa/commit/a0c357336d34902f462945931ef682a099cf43ec))
* **choreo:** add LSP semantic tokens and Zed release auto-download ([#92](https://github.com/eventsalsa/eventsalsa/issues/92)) ([69ab616](https://github.com/eventsalsa/eventsalsa/commit/69ab616d4ad181a1597e3669d88df2a1901593c2))
* **choreo:** add pure-stdlib language server and Zed extension ([#88](https://github.com/eventsalsa/eventsalsa/issues/88)) ([534c5f0](https://github.com/eventsalsa/eventsalsa/commit/534c5f0302cf8869f426335ba92dd6491b8a757b))

## 0.0.1 (2026-12-12)


### Features

* **choreo:** add choreography visualization, PR diff tooling, trace wrappers, example, and docs ([#77](https://github.com/eventsalsa/eventsalsa/issues/77)) ([0016318](https://github.com/eventsalsa/eventsalsa/commit/0016318563d6912fd6db41b23fcd59a2f1acb2c0))
