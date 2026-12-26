# Changelog

## [0.0.7](https://github.com/eventsalsa/eventsalsa/compare/cqrs/persistence/v0.0.6...cqrs/persistence/v0.0.7) (2026-12-26)


### Features

* **choreo/trace:** add ObserveAdapter-backed state helpers and contract/policy tracing ([#730](https://github.com/eventsalsa/eventsalsa/issues/730)) ([882eb31](https://github.com/eventsalsa/eventsalsa/commit/882eb3146f6354129fe7316ad96deb8fe1406351))

## [0.0.6](https://github.com/eventsalsa/eventsalsa/compare/cqrs/persistence/v0.0.5...cqrs/persistence/v0.0.6) (2026-12-26)


### Features

* **cqrs/persistence:** add read-only ObserveAdapter lifecycle hook ([#728](https://github.com/eventsalsa/eventsalsa/issues/728)) ([cf8ad5c](https://github.com/eventsalsa/eventsalsa/commit/cf8ad5c516b9f78dcc8d756e1462432631fe5543))


### Bug Fixes

* **cqrs:** replace WithErrorClassifier with ErrorClassifierMiddleware ([#727](https://github.com/eventsalsa/eventsalsa/issues/727)) ([3989981](https://github.com/eventsalsa/eventsalsa/commit/3989981bc9331fadf5f97432bc6a6ec474b4d8c8))

## [0.0.5](https://github.com/eventsalsa/eventsalsa/compare/cqrs/persistence/v0.0.4...cqrs/persistence/v0.0.5) (2026-12-26)


### Bug Fixes

* **deps:** bump downstream module go.mod pins to latest releases ([#691](https://github.com/eventsalsa/eventsalsa/issues/691)) ([e91a420](https://github.com/eventsalsa/eventsalsa/commit/e91a42040b34a96f83edf97ae9c875257f33db36))

## [0.0.4](https://github.com/eventsalsa/eventsalsa/compare/cqrs/persistence/v0.0.3...cqrs/persistence/v0.0.4) (2026-12-25)


### Bug Fixes

* **cqrs:** enforce strict IDs, retry config, event versions, causation, and envelope encryption ([#676](https://github.com/eventsalsa/eventsalsa/issues/676)) ([3f68c76](https://github.com/eventsalsa/eventsalsa/commit/3f68c76ac919c2a6c55317b5a07c5ad634f4cba2))

## [0.0.3](https://github.com/eventsalsa/eventsalsa/compare/cqrs/persistence/v0.0.2...cqrs/persistence/v0.0.3) (2026-12-14)


### Bug Fixes

* **cqrs:** return command errors by default instead of masking rejections ([#73](https://github.com/eventsalsa/eventsalsa/issues/73)) ([#108](https://github.com/eventsalsa/eventsalsa/issues/108)) ([3f105fc](https://github.com/eventsalsa/eventsalsa/commit/3f105fc6191d6fc63a374c1403e941ba5d8c8cee))

## [0.0.2](https://github.com/eventsalsa/eventsalsa/compare/cqrs/persistence/v0.0.1...cqrs/persistence/v0.0.2) (2026-12-01)


### Bug Fixes

* **deps:** bump Wave 2 modules to Wave 1 releases and re-enable in release-please ([#65](https://github.com/eventsalsa/eventsalsa/issues/65)) ([89449d9](https://github.com/eventsalsa/eventsalsa/commit/89449d9c4bfda17aa2190546106a93f7093f97dc))

## 0.0.1 (2026-11-28)


### Features

* **cqrs/persistence:** prepare initial v0.0.1 release and dependabot config ([#50](https://github.com/eventsalsa/eventsalsa/issues/50)) ([13a5aca](https://github.com/eventsalsa/eventsalsa/commit/13a5aca0ebfbe80a9d4c5fd15ff31c47fca02094))
* **spectest:** extract spectest into standalone root module ([#37](https://github.com/eventsalsa/eventsalsa/issues/37)) ([7aa58d7](https://github.com/eventsalsa/eventsalsa/commit/7aa58d72dd1a961e1ea0fd13ce670e89f9a9c233))
