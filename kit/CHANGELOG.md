# Changelog

## [0.0.43](https://github.com/eventsalsa/eventsalsa/compare/kit/v0.0.42...kit/v0.0.43) (2027-01-02)


### Performance Improvements

* **kit,styles,addons:** scope Day-2 and multi-round Gate 3 Oracle verification ([#875](https://github.com/eventsalsa/eventsalsa/issues/875)) ([aeb4d3f](https://github.com/eventsalsa/eventsalsa/commit/aeb4d3f38bc4892f9a15315400f7e19d13f68705)), refs [#786](https://github.com/eventsalsa/eventsalsa/issues/786)

## [0.0.42](https://github.com/eventsalsa/eventsalsa/compare/kit/v0.0.41...kit/v0.0.42) (2027-01-02)


### Features

* **kit,addons:** generalize specs/_*/ pass-through and OpenAPI/monorepo spec layout ([#874](https://github.com/eventsalsa/eventsalsa/issues/874)) ([d43890b](https://github.com/eventsalsa/eventsalsa/commit/d43890bd0aea527f954434b78313b8584ae64295))
* **kit,styles,addons:** promote canonical workflow skills and workflow hooks ([#871](https://github.com/eventsalsa/eventsalsa/issues/871)) ([8d84908](https://github.com/eventsalsa/eventsalsa/commit/8d84908966e066bf0bf03c3e549709cc70e21b90)), refs [#868](https://github.com/eventsalsa/eventsalsa/issues/868) [#864](https://github.com/eventsalsa/eventsalsa/issues/864)

## [0.0.41](https://github.com/eventsalsa/eventsalsa/compare/kit/v0.0.40...kit/v0.0.41) (2026-12-30)


### Bug Fixes

* **kit:** recursively validate referenced Value Object shapes and custom marshalers in eventcheck ([#830](https://github.com/eventsalsa/eventsalsa/issues/830)) ([bd9d464](https://github.com/eventsalsa/eventsalsa/commit/bd9d464201006b5186095e92fef4697bc533d8c1)), refs [#829](https://github.com/eventsalsa/eventsalsa/issues/829)

## [0.0.40](https://github.com/eventsalsa/eventsalsa/compare/kit/v0.0.39...kit/v0.0.40) (2026-12-30)


### ⚠ BREAKING CHANGES

* **kit,styles,docs:** replace embedded kit assets and packs with signed styles, addons, and .eventsalsa lockfile ([#826](https://github.com/eventsalsa/eventsalsa/issues/826))

### Features

* **kit,styles,docs:** replace embedded kit assets and packs with signed styles, addons, and .eventsalsa lockfile ([#826](https://github.com/eventsalsa/eventsalsa/issues/826)) ([276d125](https://github.com/eventsalsa/eventsalsa/commit/276d125f5517f60ae65e6a025e88d9409d8053f1))

## [0.0.39](https://github.com/eventsalsa/eventsalsa/compare/kit/v0.0.38...kit/v0.0.39) (2026-12-30)


### Features

* **styles,addons,kit,docs:** add split bundles, signing pipeline, and docs catalogs ([#823](https://github.com/eventsalsa/eventsalsa/issues/823)) ([43bf742](https://github.com/eventsalsa/eventsalsa/commit/43bf7428fcdf103e400bfe102d075c4fb4f192d9))

## [0.0.38](https://github.com/eventsalsa/eventsalsa/compare/kit/v0.0.37...kit/v0.0.38) (2026-12-30)


### Features

* **choreo,kit:** add choreo.sublime-syntax for bat/delta/Sublime with CI gate ([#815](https://github.com/eventsalsa/eventsalsa/issues/815)) ([e10695b](https://github.com/eventsalsa/eventsalsa/commit/e10695b4b038ce2f8bc8d165b90ad61d1b8d5d35))
* **kit:** adopt infra/commands and infra/public layout for dual-entry handlers ([#822](https://github.com/eventsalsa/eventsalsa/issues/822)) ([eeb0936](https://github.com/eventsalsa/eventsalsa/commit/eeb0936bfec9d9d44d60d132d1c8b83feedd7938))
* **kit:** enforce present-state-only living specs (SPEC006 & skills) ([#818](https://github.com/eventsalsa/eventsalsa/issues/818)) ([3464467](https://github.com/eventsalsa/eventsalsa/commit/3464467238421ea5938823c1d8794b5a36ed10ad))

## [0.0.37](https://github.com/eventsalsa/eventsalsa/compare/kit/v0.0.36...kit/v0.0.37) (2026-12-29)


### Features

* **kit:** add standalone guided-review opt-in add-on ([#813](https://github.com/eventsalsa/eventsalsa/issues/813)) ([ef28a25](https://github.com/eventsalsa/eventsalsa/commit/ef28a25ebd865b342098169560c1b8adf9deb899))

## [0.0.36](https://github.com/eventsalsa/eventsalsa/compare/kit/v0.0.35...kit/v0.0.36) (2026-12-28)


### Features

* **kit:** add baseline eventsalsa-testing skill and flow naming gates ([#809](https://github.com/eventsalsa/eventsalsa/issues/809)) ([7768924](https://github.com/eventsalsa/eventsalsa/commit/77689246aabaedf481b09179fc0554c63ef7148d))

## [0.0.35](https://github.com/eventsalsa/eventsalsa/compare/kit/v0.0.34...kit/v0.0.35) (2026-12-28)


### Features

* **kit:** add comment-hygiene guardrails to rules and skills ([#806](https://github.com/eventsalsa/eventsalsa/issues/806)) ([ac6ef79](https://github.com/eventsalsa/eventsalsa/commit/ac6ef79b5a2514ebf820a63b2e71809258866e6e))

## [0.0.34](https://github.com/eventsalsa/eventsalsa/compare/kit/v0.0.33...kit/v0.0.34) (2026-12-28)


### Bug Fixes

* **kit:** tighten SealedPayload grouping boundaries in encryption guidance ([#803](https://github.com/eventsalsa/eventsalsa/issues/803)) ([bcf96f3](https://github.com/eventsalsa/eventsalsa/commit/bcf96f31f2dd375910b3cf2131a4cb77533a1ce5))

## [0.0.33](https://github.com/eventsalsa/eventsalsa/compare/kit/v0.0.32...kit/v0.0.33) (2026-12-28)


### Bug Fixes

* **kit:** resolve latest CLI release versions dynamically across READMEs and docs ([#801](https://github.com/eventsalsa/eventsalsa/issues/801)) ([d8e589c](https://github.com/eventsalsa/eventsalsa/commit/d8e589cc343c3535890998ffed56e71f0e82fd83))

## [0.0.32](https://github.com/eventsalsa/eventsalsa/compare/kit/v0.0.31...kit/v0.0.32) (2026-12-28)


### Features

* **choreo:** support conditional when guards on event publishes clauses ([#793](https://github.com/eventsalsa/eventsalsa/issues/793)) ([05948ce](https://github.com/eventsalsa/eventsalsa/commit/05948ceae9b6ef3738b832512d0ca4c5a7f10467)), refs [#783](https://github.com/eventsalsa/eventsalsa/issues/783)

## [0.0.31](https://github.com/eventsalsa/eventsalsa/compare/kit/v0.0.30...kit/v0.0.31) (2026-12-27)


### Features

* **dlq:** add extensible ErrorClass type with standard constants ([e63a29b](https://github.com/eventsalsa/eventsalsa/commit/e63a29b813d4038bdfa1b3207bd8803d40e608a0))


### Bug Fixes

* **kit:** align local and CI verification build tags and choreo verify usage ([49e1074](https://github.com/eventsalsa/eventsalsa/commit/49e1074d2d2e1eca9abc7b3b040602d313fc09be)), refs [#776](https://github.com/eventsalsa/eventsalsa/issues/776)

## [0.0.30](https://github.com/eventsalsa/eventsalsa/compare/kit/v0.0.29...kit/v0.0.30) (2026-12-27)


### Features

* **kit:** add eventsalsa-runtime-config baseline skill ([#756](https://github.com/eventsalsa/eventsalsa/issues/756)) ([a84e13d](https://github.com/eventsalsa/eventsalsa/commit/a84e13d0c002e62d12b5da36b116f4d90b1f879c))
* **kit:** add opt-in dlq add-on with consumer, watermill, and CLI references ([#765](https://github.com/eventsalsa/eventsalsa/issues/765)) ([24363f1](https://github.com/eventsalsa/eventsalsa/commit/24363f11ad02d121bf2513b7c3ad25935c296e97))
* **kit:** add schema-isolation opt-in add-on ([#757](https://github.com/eventsalsa/eventsalsa/issues/757)) ([8f43bc0](https://github.com/eventsalsa/eventsalsa/commit/8f43bc01e0266f362d578297e0c5360716b1f921))
* **kit:** add testing-e2e opt-in add-on with Venom and Bruno OpenCollection references ([#758](https://github.com/eventsalsa/eventsalsa/issues/758)) ([2370842](https://github.com/eventsalsa/eventsalsa/commit/2370842d82e3faa5e9bb07e60a36fb651ff9ae8f))
* **kit:** redesign kit skills around tactical-to-interpretation guardrails and offline references ([#748](https://github.com/eventsalsa/eventsalsa/issues/748)) ([99a03a6](https://github.com/eventsalsa/eventsalsa/commit/99a03a6d066d299f700713a1ca2de0fe9a7935a6))

## [0.0.29](https://github.com/eventsalsa/eventsalsa/compare/kit/v0.0.28...kit/v0.0.29) (2026-12-26)


### Bug Fixes

* **kit:** enforce Gate 2/3 orchestration, scope EVENT006, and harden DLQ/snapshot guidance ([#744](https://github.com/eventsalsa/eventsalsa/issues/744)) ([8b3ff6b](https://github.com/eventsalsa/eventsalsa/commit/8b3ff6bd64b3f414c1f2d809dce4a973f08985b9))

## [0.0.28](https://github.com/eventsalsa/eventsalsa/compare/kit/v0.0.27...kit/v0.0.28) (2026-12-26)


### Bug Fixes

* **kit:** tighten spec-workflow Gate 2/3, two-session oracle execution, and Day-0 specs hygiene ([#733](https://github.com/eventsalsa/eventsalsa/issues/733)) ([139c4b4](https://github.com/eventsalsa/eventsalsa/commit/139c4b4008153ffae43bb02a384482fb872480c0))

## [0.0.27](https://github.com/eventsalsa/eventsalsa/compare/kit/v0.0.26...kit/v0.0.27) (2026-12-26)


### Bug Fixes

* **kit:** document WithStateInlineProjections in eventsalsa-choreo-trace ([#732](https://github.com/eventsalsa/eventsalsa/issues/732)) ([eaa0bae](https://github.com/eventsalsa/eventsalsa/commit/eaa0baec17b4159cd5676a500f015919219b0540))

## [0.0.26](https://github.com/eventsalsa/eventsalsa/compare/kit/v0.0.25...kit/v0.0.26) (2026-12-26)


### Bug Fixes

* **kit:** auto-detect state-based contexts for EVENT006 encryption parity ([#726](https://github.com/eventsalsa/eventsalsa/issues/726)) ([73c869f](https://github.com/eventsalsa/eventsalsa/commit/73c869fe7624d621a514cbf035b039ec444e3c82))

## [0.0.25](https://github.com/eventsalsa/eventsalsa/compare/kit/v0.0.24...kit/v0.0.25) (2026-12-26)


### Features

* **kit:** define trust-boundary error opacity and protocol decoupling in rules and skills ([#693](https://github.com/eventsalsa/eventsalsa/issues/693)) ([0bf7e75](https://github.com/eventsalsa/eventsalsa/commit/0bf7e758cb1b995b452749c9e840f7feb1470aa2))

## [0.0.24](https://github.com/eventsalsa/eventsalsa/compare/kit/v0.0.23...kit/v0.0.24) (2026-12-25)


### ⚠ BREAKING CHANGES

* **cqrs:** remove WithMaskRejections and make snapshot save errors fail loudly by default ([#667](https://github.com/eventsalsa/eventsalsa/issues/667))

### Bug Fixes

* **choreo/trace:** remove silent bc prefix rewriting on inline projections ([7f3bcfa](https://github.com/eventsalsa/eventsalsa/commit/7f3bcfa29cf533693f982e87a706194bc97b42db)), refs [#519](https://github.com/eventsalsa/eventsalsa/issues/519)
* **choreo:** enforce strict options and explicit projection/reactor wrappers ([#678](https://github.com/eventsalsa/eventsalsa/issues/678)) ([644a345](https://github.com/eventsalsa/eventsalsa/commit/644a3459066eafc3a2b2af75ac36eca2e2339120)), refs [#609](https://github.com/eventsalsa/eventsalsa/issues/609) [#610](https://github.com/eventsalsa/eventsalsa/issues/610)
* **cqrs:** enforce strict IDs, retry config, event versions, causation, and envelope encryption ([#676](https://github.com/eventsalsa/eventsalsa/issues/676)) ([3f68c76](https://github.com/eventsalsa/eventsalsa/commit/3f68c76ac919c2a6c55317b5a07c5ad634f4cba2))
* **cqrs:** remove WithMaskRejections and make snapshot save errors fail loudly by default ([#667](https://github.com/eventsalsa/eventsalsa/issues/667)) ([72141be](https://github.com/eventsalsa/eventsalsa/commit/72141be43a3c2f5fa88e88e6dc21de09e1cfbde4))
* **kit:** enforce strict add-ons markers, discovery, git, sniffing, and markdown links ([#681](https://github.com/eventsalsa/eventsalsa/issues/681)) ([7306255](https://github.com/eventsalsa/eventsalsa/commit/7306255b791c5e59ef9eef0a5a30391c8f32ff66))
* **kit:** enforce strict specs, EVENT006, event dir, and git repo resolution ([#669](https://github.com/eventsalsa/eventsalsa/issues/669)) ([5d0f7aa](https://github.com/eventsalsa/eventsalsa/commit/5d0f7aa0750b9b63c5df576ccf6ad9f7bb2b9e91))
* **kit:** fail on missing/ambiguous Go modules and unknown .choreo syntax in eventcheck ([#666](https://github.com/eventsalsa/eventsalsa/issues/666)) ([00adf7b](https://github.com/eventsalsa/eventsalsa/commit/00adf7b98525037d3b4ee657b10f7685446fa762)), refs [#573](https://github.com/eventsalsa/eventsalsa/issues/573) [#574](https://github.com/eventsalsa/eventsalsa/issues/574) [#575](https://github.com/eventsalsa/eventsalsa/issues/575)
* **snapshot:** enforce strict gzip arity and upfront level validation ([#686](https://github.com/eventsalsa/eventsalsa/issues/686)) ([302500f](https://github.com/eventsalsa/eventsalsa/commit/302500fa75d1709fa62ff1293c207ed430d97668)), refs [#629](https://github.com/eventsalsa/eventsalsa/issues/629)

## [0.0.23](https://github.com/eventsalsa/eventsalsa/compare/kit/v0.0.22...kit/v0.0.23) (2026-12-25)


### ⚠ BREAKING CHANGES

* **encryption:** hash.NewHMACHasher now returns (*hash.HMACHasher, error) and returns an error wrapping encryption.ErrInvalidConfig when key is empty.

### Bug Fixes

* **encryption:** return error on empty key and copy key slice in hash.NewHMACHasher ([#438](https://github.com/eventsalsa/eventsalsa/issues/438)) ([aa671e2](https://github.com/eventsalsa/eventsalsa/commit/aa671e2de9a48a6353a927badc2223ed569ce0ee)), refs [#374](https://github.com/eventsalsa/eventsalsa/issues/374)
* **kit:** align skill metadata keys, sentinels, defaults, and interfaces ([#489](https://github.com/eventsalsa/eventsalsa/issues/489)) ([7fc2d65](https://github.com/eventsalsa/eventsalsa/commit/7fc2d6592bbc09fb2917c07cc06a4ed2c5fa80bc))
* **kit:** align storming and encryption skills with runtime behavior ([#451](https://github.com/eventsalsa/eventsalsa/issues/451)) ([bd4e3a9](https://github.com/eventsalsa/eventsalsa/commit/bd4e3a99450e0e26e3915069893453aadcd0568f))
* **kit:** avoid sniffGitBlobs deadlock on early batch-stream read error ([#452](https://github.com/eventsalsa/eventsalsa/issues/452)) ([8018ae3](https://github.com/eventsalsa/eventsalsa/commit/8018ae3e3e6585346ed44c346efa6537fb988e8f))
* **kit:** contain speccheck relative links and file reads within specsRoot ([#492](https://github.com/eventsalsa/eventsalsa/issues/492)) ([c6462dd](https://github.com/eventsalsa/eventsalsa/commit/c6462dd8a37df6bf1c44dc7056f0c095a716c6ac))
* **kit:** fix speccheck extension casing, link unescaping, and Markdown patterns ([#490](https://github.com/eventsalsa/eventsalsa/issues/490)) ([adb90bd](https://github.com/eventsalsa/eventsalsa/commit/adb90bd6cb468009a04de9252e6a14ab00b3eb7a))
* **kit:** handle embedded structs, generics, key swaps, and vN imports in eventcheck ([#491](https://github.com/eventsalsa/eventsalsa/issues/491)) ([c47db30](https://github.com/eventsalsa/eventsalsa/commit/c47db30c93848f5db1bff63aca14eef639dfcb1e))
* **kit:** harden AGENTS.md marker pairing and scope readAddonsMarker ([#453](https://github.com/eventsalsa/eventsalsa/issues/453)) ([33523fc](https://github.com/eventsalsa/eventsalsa/commit/33523fc7be46040b952127b47c3904342d3ca83c))
* **kit:** reject symlink escapes outside ProjectDir in Install and Sync ([#420](https://github.com/eventsalsa/eventsalsa/issues/420)) ([e16509c](https://github.com/eventsalsa/eventsalsa/commit/e16509caa157a7f6079f36f803ae23a51a69f93b)), refs [#407](https://github.com/eventsalsa/eventsalsa/issues/407)
* **kit:** reject unexpected CLI args and validate symlinks before writes ([#488](https://github.com/eventsalsa/eventsalsa/issues/488)) ([ef5f19f](https://github.com/eventsalsa/eventsalsa/commit/ef5f19f0dfd321a1eee9590f96106a60796d4618)), refs [#414](https://github.com/eventsalsa/eventsalsa/issues/414)
* **kit:** scope EVENT006 generatedFiles per version and align discovery parity ([#493](https://github.com/eventsalsa/eventsalsa/issues/493)) ([e4d0913](https://github.com/eventsalsa/eventsalsa/commit/e4d09135ba4fc1116e5b6676e4b83f911bd53a74))

## [0.0.22](https://github.com/eventsalsa/eventsalsa/compare/kit/v0.0.21...kit/v0.0.22) (2026-12-24)


### Features

* **kit:** add eventsalsa-configure skill for Day-0 setup and add-on bootstrapping ([#349](https://github.com/eventsalsa/eventsalsa/issues/349)) ([fd313cf](https://github.com/eventsalsa/eventsalsa/commit/fd313cf82e5174ff4eba545c47993521781131c0))
* **kit:** add opt-in ux add-on and specs/_ux/ pass-through in check-specs ([#353](https://github.com/eventsalsa/eventsalsa/issues/353)) ([28e8b35](https://github.com/eventsalsa/eventsalsa/commit/28e8b3550e39e37ef9dd65c75aa60a113501dc48)), refs [#352](https://github.com/eventsalsa/eventsalsa/issues/352)

## [0.0.21](https://github.com/eventsalsa/eventsalsa/compare/kit/v0.0.20...kit/v0.0.21) (2026-12-23)


### Features

* **kit:** add eventsalsa-refactoring skill for anti-stacking and package placement ([#326](https://github.com/eventsalsa/eventsalsa/issues/326)) ([938222c](https://github.com/eventsalsa/eventsalsa/commit/938222c77c275e7ef010d8f00644d6df712f2c01))


### Bug Fixes

* **choreo,kit:** clarify choreo check -diff usage vs choreo diff -base ([#344](https://github.com/eventsalsa/eventsalsa/issues/344)) ([b49a30f](https://github.com/eventsalsa/eventsalsa/commit/b49a30f967dd2fba4ef70a4dd53ea424b801b8fd)), refs [#335](https://github.com/eventsalsa/eventsalsa/issues/335)
* **kit/eventcheck:** normalize versioned eventmap-gen -input roots for EVENT006 ([#339](https://github.com/eventsalsa/eventsalsa/issues/339)) ([7d6d029](https://github.com/eventsalsa/eventsalsa/commit/7d6d02957d139173d04e910a257c3315213f2e6e)), refs [#329](https://github.com/eventsalsa/eventsalsa/issues/329)
* **kit:** add go.mod tool pinning examples and gosec generator note ([#345](https://github.com/eventsalsa/eventsalsa/issues/345)) ([3cb0d99](https://github.com/eventsalsa/eventsalsa/commit/3cb0d991f959a3ff19f8f7ac1c933cae6209c761)), refs [#336](https://github.com/eventsalsa/eventsalsa/issues/336)
* **kit:** clarify state-based [@encrypt](https://github.com/encrypt) eventmap-gen usage and Go 1.27 uuid.Nil() ([#342](https://github.com/eventsalsa/eventsalsa/issues/342)) ([4c2d632](https://github.com/eventsalsa/eventsalsa/commit/4c2d6324ecdb861512e658cc746873f938784128)), refs [#332](https://github.com/eventsalsa/eventsalsa/issues/332)
* **kit:** document redacted projection codecs, erasure locking, and durable poison for ErrKeyNotFound ([#337](https://github.com/eventsalsa/eventsalsa/issues/337)) ([bb8229c](https://github.com/eventsalsa/eventsalsa/commit/bb8229c70dbdf64fb77c33b72fc7957d702621d8))
* **kit:** enforce single-aggregate write boundary across tactical, CQRS, and Oracle skills ([#343](https://github.com/eventsalsa/eventsalsa/issues/343)) ([460cc82](https://github.com/eventsalsa/eventsalsa/commit/460cc82fccbd6af936f1e8a26fed7917562b2c34))
* **kit:** split Phase B builder work into incremental checkpoints ([#341](https://github.com/eventsalsa/eventsalsa/issues/341)) ([972ccda](https://github.com/eventsalsa/eventsalsa/commit/972ccda6f25b907c382c6bf97ee157d9abf97619))
* **kit:** warn that global Watermill router middleware wraps outbox forwarder ([#338](https://github.com/eventsalsa/eventsalsa/issues/338)) ([140c1a3](https://github.com/eventsalsa/eventsalsa/commit/140c1a3e7c0cf62249ef32a54177a8090db42092)), refs [#328](https://github.com/eventsalsa/eventsalsa/issues/328)

## [0.0.20](https://github.com/eventsalsa/eventsalsa/compare/kit/v0.0.19...kit/v0.0.20) (2026-12-23)


### Features

* **kit:** document policy when guards in eventsalsa-choreo skill ([#316](https://github.com/eventsalsa/eventsalsa/issues/316)) ([a692615](https://github.com/eventsalsa/eventsalsa/commit/a6926155253a8ebc8930479d4fea633301b91364))

## [0.0.19](https://github.com/eventsalsa/eventsalsa/compare/kit/v0.0.18...kit/v0.0.19) (2026-12-23)


### Bug Fixes

* **choreo,kit:** prefer MCP choreo_render over CLI and publish server instructions ([#313](https://github.com/eventsalsa/eventsalsa/issues/313)) ([63ba8b1](https://github.com/eventsalsa/eventsalsa/commit/63ba8b1e3c1f9c774daa1a7bb676c7543a74d454)), refs [#311](https://github.com/eventsalsa/eventsalsa/issues/311)
* **kit:** document eventmap-gen -upcast and trace.WithPolicy ([#310](https://github.com/eventsalsa/eventsalsa/issues/310)) ([87922f2](https://github.com/eventsalsa/eventsalsa/commit/87922f20361ff8c4aaa94c482c7faa777f74fa39))

## [0.0.18](https://github.com/eventsalsa/eventsalsa/compare/kit/v0.0.17...kit/v0.0.18) (2026-12-22)


### Bug Fixes

* **kit:** fold Iteration 8 architectural skill polish ([#304](https://github.com/eventsalsa/eventsalsa/issues/304)) ([782ad51](https://github.com/eventsalsa/eventsalsa/commit/782ad512031c7ef7b808e583988b77d939f66d39)), refs [#156](https://github.com/eventsalsa/eventsalsa/issues/156)

## [0.0.17](https://github.com/eventsalsa/eventsalsa/compare/kit/v0.0.16...kit/v0.0.17) (2026-12-22)


### Bug Fixes

* **kit:** include encryption-in-transit scope in eventsalsa-encryption description ([#299](https://github.com/eventsalsa/eventsalsa/issues/299)) ([20e56dd](https://github.com/eventsalsa/eventsalsa/commit/20e56ddd19b825126e2c645245476b27f776401d)), refs [#206](https://github.com/eventsalsa/eventsalsa/issues/206)

## [0.0.16](https://github.com/eventsalsa/eventsalsa/compare/kit/v0.0.15...kit/v0.0.16) (2026-12-22)


### Bug Fixes

* **kit:** add Iter 7 projection, CQRS bypass, file stacking, and skill refinements ([#289](https://github.com/eventsalsa/eventsalsa/issues/289)) ([5abd951](https://github.com/eventsalsa/eventsalsa/commit/5abd951be4636c58e8c131d08b4bf8220ed7bfe2))

## [0.0.15](https://github.com/eventsalsa/eventsalsa/compare/kit/v0.0.14...kit/v0.0.15) (2026-12-22)


### Features

* **consumer,docs,kit:** add transactional TxReactor handler shape ([#284](https://github.com/eventsalsa/eventsalsa/issues/284)) ([d70f737](https://github.com/eventsalsa/eventsalsa/commit/d70f73769f61a2a4aa121b549804377c9ce2d7cc)), refs [#278](https://github.com/eventsalsa/eventsalsa/issues/278)
* **kit,docs:** promote watermill to baseline with BYTEA outbox, encryption, and worker cmd rules ([#287](https://github.com/eventsalsa/eventsalsa/issues/287)) ([7c9077f](https://github.com/eventsalsa/eventsalsa/commit/7c9077f0e60ea37cfcb4772788a425ecf65e2e45))

## [0.0.14](https://github.com/eventsalsa/eventsalsa/compare/kit/v0.0.13...kit/v0.0.14) (2026-12-21)


### Features

* **choreo/trace,kit:** add WithEventStepID, TxBuffer, and test-only boundary docs ([#262](https://github.com/eventsalsa/eventsalsa/issues/262)) ([da2ad64](https://github.com/eventsalsa/eventsalsa/commit/da2ad64cbb1eb3310ff7461963bdc8f8f94f1000)), refs [#250](https://github.com/eventsalsa/eventsalsa/issues/250)

## [0.0.13](https://github.com/eventsalsa/eventsalsa/compare/kit/v0.0.12...kit/v0.0.13) (2026-12-21)


### ⚠ BREAKING CHANGES

* **kit,docs:** kit/speccheck removes CodeInlineActor (SPEC005) and removes actors.choreo from the strict specs/ allowlist (SPEC001). Declare actor and external triggers inside context blocks under specs/<ctx>/*.choreo instead.

### Features

* **kit,docs:** drop actors.choreo/SPEC005 and fold Iter 6 skill refinements ([#254](https://github.com/eventsalsa/eventsalsa/issues/254)) ([5c8ae24](https://github.com/eventsalsa/eventsalsa/commit/5c8ae240ff6264678db3022d0e9c102d118f2950)), refs [#252](https://github.com/eventsalsa/eventsalsa/issues/252) [#251](https://github.com/eventsalsa/eventsalsa/issues/251)

## [0.0.12](https://github.com/eventsalsa/eventsalsa/compare/kit/v0.0.11...kit/v0.0.12) (2026-12-21)


### Features

* **encryption:** add DeleteKeys for reusable scopes without tombstones ([#243](https://github.com/eventsalsa/eventsalsa/issues/243)) ([b4795c6](https://github.com/eventsalsa/eventsalsa/commit/b4795c6cc442ab9b08a772a658c7e857e31fe7f0))

## [0.0.11](https://github.com/eventsalsa/eventsalsa/compare/kit/v0.0.10...kit/v0.0.11) (2026-12-20)


### Features

* **choreo,kit:** enforce spec-to-trace zero-diff parity and add -&gt; noop outcome ([#230](https://github.com/eventsalsa/eventsalsa/issues/230)) ([d9e06e0](https://github.com/eventsalsa/eventsalsa/commit/d9e06e0bd3f7e70e5d0a90b850c8f19fcb57318c))
* **kit,docs:** finish monorepo internal layout and CI/docs parity notes ([#227](https://github.com/eventsalsa/eventsalsa/issues/227)) ([e388d0d](https://github.com/eventsalsa/eventsalsa/commit/e388d0d43940c1c1d0db7057d3713a4f74f8e527)), refs [#211](https://github.com/eventsalsa/eventsalsa/issues/211) [#212](https://github.com/eventsalsa/eventsalsa/issues/212)

## [0.0.10](https://github.com/eventsalsa/eventsalsa/compare/kit/v0.0.9...kit/v0.0.10) (2026-12-20)


### Features

* **kit:** define canonical infra subpackage layout in boundaries skill ([#220](https://github.com/eventsalsa/eventsalsa/issues/220)) ([72065df](https://github.com/eventsalsa/eventsalsa/commit/72065df7c6861b7a4838bec5e4311696caeac2d2))
* **kit:** scope storming sessions to event_storming/ and wire eventsalsa-choreo MCP ([#224](https://github.com/eventsalsa/eventsalsa/issues/224)) ([c84fd38](https://github.com/eventsalsa/eventsalsa/commit/c84fd387f496da7e070d8171f2b7c49ec5b864d0))


### Bug Fixes

* **kit:** correct storming MCP/CLI flags, -root caveat, and canonical fmt ([#226](https://github.com/eventsalsa/eventsalsa/issues/226)) ([adf4aa9](https://github.com/eventsalsa/eventsalsa/commit/adf4aa94d3356233dc06ea3d91889130e5f1c1fa)), refs [#224](https://github.com/eventsalsa/eventsalsa/issues/224)
* **kit:** guide migrate-gen invocation via module-qualified go run ([#216](https://github.com/eventsalsa/eventsalsa/issues/216)) ([58671bb](https://github.com/eventsalsa/eventsalsa/commit/58671bbd04bf72fd0a348da25db2fe6b6e642942)), refs [#212](https://github.com/eventsalsa/eventsalsa/issues/212)
* **kit:** note watermill-sql JSON text adaptation for pgx QueryExecModeExec ([#217](https://github.com/eventsalsa/eventsalsa/issues/217)) ([d3e3e21](https://github.com/eventsalsa/eventsalsa/commit/d3e3e21581ebc4f0bae10ee45c58cf2cf290a0b8)), refs [#212](https://github.com/eventsalsa/eventsalsa/issues/212)

## [0.0.9](https://github.com/eventsalsa/eventsalsa/compare/kit/v0.0.8...kit/v0.0.9) (2026-12-18)


### Features

* **kit,docs:** add eventsalsa check-specs and remove root domain.md ([#193](https://github.com/eventsalsa/eventsalsa/issues/193)) ([6312c1d](https://github.com/eventsalsa/eventsalsa/commit/6312c1d0c145cbe629cdab858610fafeab2fb54c))
* **kit,docs:** add standalone monorepo add-on and CI/release alignment ([#195](https://github.com/eventsalsa/eventsalsa/issues/195)) ([cef6eab](https://github.com/eventsalsa/eventsalsa/commit/cef6eab05c167df2b57f1efa386ec27f775323ab))
* **kit,docs:** formalize specs/ bundle with domain.md and infra.md ([#190](https://github.com/eventsalsa/eventsalsa/issues/190)) ([094f138](https://github.com/eventsalsa/eventsalsa/commit/094f138eb9dc5ba433f1174c34814f82e2e54d88))
* **kit:** add encryption add-on, EVENT006 parity, and explicit tx alignment ([#204](https://github.com/eventsalsa/eventsalsa/issues/204)) ([44b0c90](https://github.com/eventsalsa/eventsalsa/commit/44b0c900da6e7b60970465e7843f6928eebd6b81))


### Bug Fixes

* **kit,docs:** allow open decisions in loose mode and storming ([#194](https://github.com/eventsalsa/eventsalsa/issues/194)) ([a4b8d48](https://github.com/eventsalsa/eventsalsa/commit/a4b8d48c32a4433d18e93d19af768fe76b0bd372))

## [0.0.8](https://github.com/eventsalsa/eventsalsa/compare/kit/v0.0.7...kit/v0.0.8) (2026-12-17)


### Features

* **kit,docs:** provide eventsalsa CLI, recommended pack, and updated workflow docs ([#187](https://github.com/eventsalsa/eventsalsa/issues/187)) ([8b518f0](https://github.com/eventsalsa/eventsalsa/commit/8b518f0ca87c6366ae99bcd19508cbbde9de9ba9))

## 0.0.7 (2026-12-17)


### Features

* **kit:** enforce go:generate baseline and oracle layout audit ([#181](https://github.com/eventsalsa/eventsalsa/issues/181)) ([66c35da](https://github.com/eventsalsa/eventsalsa/commit/66c35da1ab2ac28d13da054c2254c91d6f7aa103)), refs [#156](https://github.com/eventsalsa/eventsalsa/issues/156)

## 0.0.6 (2026-12-17)


### Features

* **cqrs,kit:** add optional command/query isolation guard middlewares ([#176](https://github.com/eventsalsa/eventsalsa/issues/176)) ([512bc78](https://github.com/eventsalsa/eventsalsa/commit/512bc78b41270d9e8a9b28341804fd04bbefb65c))
* **kit:** add package-layout skill, simplify factory to 3 roles, and refine oracle and postgres skills ([#173](https://github.com/eventsalsa/eventsalsa/issues/173)) ([9480e36](https://github.com/eventsalsa/eventsalsa/commit/9480e36dfa9d190577e642ae96d9be9818ca4e6f))

## 0.0.5 (2026-12-16)


### Features

* **kit:** add architect-led eventsalsa-factory workflow and remove edge-case clutter ([#169](https://github.com/eventsalsa/eventsalsa/issues/169)) ([48530f0](https://github.com/eventsalsa/eventsalsa/commit/48530f0a3593bdcc44e67a402c9090edfd280e2b))

## 0.0.4 (2026-12-16)


### ⚠ BREAKING CHANGES

* **kit:** standardize on .agents/AGENTS.md baseline with claude symlinks ([#157](https://github.com/eventsalsa/eventsalsa/issues/157))

### Bug Fixes

* **kit:** harden skills and docs from [#156](https://github.com/eventsalsa/eventsalsa/issues/156) Iteration 1 benchmark ([#167](https://github.com/eventsalsa/eventsalsa/issues/167)) ([9a04479](https://github.com/eventsalsa/eventsalsa/commit/9a044795b9406b0a7eba0c70b5904613760178ff))


### Code Refactoring

* **kit:** standardize on .agents/AGENTS.md baseline with claude symlinks ([#157](https://github.com/eventsalsa/eventsalsa/issues/157)) ([0611c38](https://github.com/eventsalsa/eventsalsa/commit/0611c38ca65a961c4c3e4f982efcab91e086e46e))

## 0.0.3 (2026-12-15)


### Features

* **kit:** add opt-in pr-workflows add-on for choreo PR integration ([#143](https://github.com/eventsalsa/eventsalsa/issues/143)) ([351b040](https://github.com/eventsalsa/eventsalsa/commit/351b040d98e6e37e9542e1fc641952fa28d50404))
* **kit:** add opt-in storming add-on for domain experts ([#147](https://github.com/eventsalsa/eventsalsa/issues/147)) ([6a0ce6f](https://github.com/eventsalsa/eventsalsa/commit/6a0ce6f268212bd3751f2f88baea8e487ccde044))
* **kit:** enforce single-aggregate tx and ban client orchestration ([#141](https://github.com/eventsalsa/eventsalsa/issues/141)) ([e08a5a1](https://github.com/eventsalsa/eventsalsa/commit/e08a5a152238808392e2c0a2be8fb733217d65cc))
* **release:** publish choreo and eventsalsa CLI binaries via GoReleaser v2 ([#150](https://github.com/eventsalsa/eventsalsa/issues/150)) ([9725926](https://github.com/eventsalsa/eventsalsa/commit/9725926dc3b7ff2a24efdc636343b96d33082163))


### Bug Fixes

* **kit:** remove setup-only boilerplate and duplicate sections from generated AGENTS.md ([#142](https://github.com/eventsalsa/eventsalsa/issues/142)) ([88c61e7](https://github.com/eventsalsa/eventsalsa/commit/88c61e7f55a6ff8f57fec9a2ec6caed8786fe052))

## 0.0.2 (2026-12-14)


### Features

* **kit:** add fx add-on, per-context go-arch-lint guidance, and -discovery mode ([#134](https://github.com/eventsalsa/eventsalsa/issues/134)) ([5c21253](https://github.com/eventsalsa/eventsalsa/commit/5c2125386a927ad9278274d7760c05be19bf8694))

## 0.0.1 (2026-12-14)


### ⚠ BREAKING CHANGES

* **kit:** drop check-arch and sniff eventmap-gen usages in eventcheck ([#129](https://github.com/eventsalsa/eventsalsa/issues/129))

### Features

* **choreo,kit,docs:** recommend context-scoped multi-file .choreo layout ([#121](https://github.com/eventsalsa/eventsalsa/issues/121)) ([c30a968](https://github.com/eventsalsa/eventsalsa/commit/c30a968b0f868d8c09f0366da597abbf1b1fe850)), closes [#103](https://github.com/eventsalsa/eventsalsa/issues/103)
* **choreo:** distinguish read-model Projectors from side-effecting Reactors ([#94](https://github.com/eventsalsa/eventsalsa/issues/94)) ([#109](https://github.com/eventsalsa/eventsalsa/issues/109)) ([4a1d153](https://github.com/eventsalsa/eventsalsa/commit/4a1d1530dc3c0490f07a41e06cf8d2fc8b611397))
* **kit,choreo,docs:** document and highlight Event Storming actors ([#107](https://github.com/eventsalsa/eventsalsa/issues/107)) ([e24bde2](https://github.com/eventsalsa/eventsalsa/commit/e24bde20eb45f638cd954f5ca9fc40b28134b052)), closes [#93](https://github.com/eventsalsa/eventsalsa/issues/93)
* **kit,docs:** add eventsalsa/kit skills kit, architecture checker, and docs ([#89](https://github.com/eventsalsa/eventsalsa/issues/89)) ([5253f82](https://github.com/eventsalsa/eventsalsa/commit/5253f82ad0b527326d809d17edcc48d19b75b162))
* **kit,docs:** add optional add-on context packs (-addons) ([#98](https://github.com/eventsalsa/eventsalsa/issues/98)) ([15a8ad0](https://github.com/eventsalsa/eventsalsa/commit/15a8ad04b636401176f7e0bb123008ba6d52ab19))
* **kit:** add buf-breaking domain event linter check-events ([#91](https://github.com/eventsalsa/eventsalsa/issues/91)) ([#110](https://github.com/eventsalsa/eventsalsa/issues/110)) ([6bbe383](https://github.com/eventsalsa/eventsalsa/commit/6bbe3831b646cfc9eb2eb43a6f900a7cc1fbc249))
* **kit:** add choreo workflow add-on and overhaul ecosystem add-ons ([#115](https://github.com/eventsalsa/eventsalsa/issues/115)) ([d3cd38a](https://github.com/eventsalsa/eventsalsa/commit/d3cd38a7cfe1045f1a16f9dfb05a55549129979a))
* **kit:** add component add-ons for postgres, store, consumer, watermill, and encryption ([#114](https://github.com/eventsalsa/eventsalsa/issues/114)) ([72e776b](https://github.com/eventsalsa/eventsalsa/commit/72e776b734cb649d9c4f43e520aaf6a432612400))
* **kit:** add curated add-on bundle packs (-packs) ([#116](https://github.com/eventsalsa/eventsalsa/issues/116)) ([26ce81a](https://github.com/eventsalsa/eventsalsa/commit/26ce81aaf5fb7c6a3ad618edb75ec1595c45427d))
* **kit:** promote anti-stacking, v1/v2 event, and upcasting rules to core ([#97](https://github.com/eventsalsa/eventsalsa/issues/97)) ([18293b5](https://github.com/eventsalsa/eventsalsa/commit/18293b5b6ec689e1aac0fd477093290c35aea362))


### Code Refactoring

* **kit:** drop check-arch and sniff eventmap-gen usages in eventcheck ([#129](https://github.com/eventsalsa/eventsalsa/issues/129)) ([9322968](https://github.com/eventsalsa/eventsalsa/commit/9322968fb7c799a64a47e5083e503022e0f8d7b2))
