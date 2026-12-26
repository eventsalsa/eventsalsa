# Changelog

## [0.0.4](https://github.com/eventsalsa/eventsalsa/compare/encryption/kek/awskms/v0.0.3...encryption/kek/awskms/v0.0.4) (2026-12-26)


### Bug Fixes

* **deps:** bump downstream module go.mod pins to latest releases ([#691](https://github.com/eventsalsa/eventsalsa/issues/691)) ([e91a420](https://github.com/eventsalsa/eventsalsa/commit/e91a42040b34a96f83edf97ae9c875257f33db36))

## [0.0.3](https://github.com/eventsalsa/eventsalsa/compare/encryption/kek/awskms/v0.0.2...encryption/kek/awskms/v0.0.3) (2026-12-25)


### Bug Fixes

* **encryption:** enforce strict options, deterministic key loading, explicit migration config, typed LRU list, and nil-receiver panic ([#682](https://github.com/eventsalsa/eventsalsa/issues/682)) ([ad8a5ba](https://github.com/eventsalsa/eventsalsa/commit/ad8a5ba0edaa95d74fefffb6eed07e7b7af2775d))

## [0.0.2](https://github.com/eventsalsa/eventsalsa/compare/encryption/kek/awskms/v0.0.1...encryption/kek/awskms/v0.0.2) (2026-12-25)


### Bug Fixes

* **encryption/kek/awskms:** wrap Rewrap failures as ErrDecryption and compare clients safely ([#464](https://github.com/eventsalsa/eventsalsa/issues/464)) ([1a4eae3](https://github.com/eventsalsa/eventsalsa/commit/1a4eae38fd2790ea14b264d377110acb3ca67cf4))
* **encryption:** preserve transient and context KMS errors in awskms and gcpkms ([#469](https://github.com/eventsalsa/eventsalsa/issues/469)) ([2918241](https://github.com/eventsalsa/eventsalsa/commit/29182413c851b6aa766c42dd08083f059f4d82b5))

## 0.0.1 (2026-11-19)


### ⚠ BREAKING CHANGES

* **encryption/kek:** Module path moved to eventsalsa.dev/encryption/kek/awskms requiring eventsalsa.dev/encryption v0.1.0.

### Features

* **encryption/kek:** initialize awskms submodule at eventsalsa.dev ([fae67a3](https://github.com/eventsalsa/eventsalsa/commit/fae67a303def5022bbded4cddf407e97d329e461))
