# Changelog

## [0.0.2](https://github.com/eventsalsa/eventsalsa/compare/encryption/kek/awskms/v0.0.1...encryption/kek/awskms/v0.0.2) (2026-12-25)


### Bug Fixes

* **encryption/kek/awskms:** wrap Rewrap failures as ErrDecryption and compare clients safely ([#464](https://github.com/eventsalsa/eventsalsa/issues/464)) ([1a4eae3](https://github.com/eventsalsa/eventsalsa/commit/1a4eae38fd2790ea14b264d377110acb3ca67cf4))
* **encryption:** preserve transient and context KMS errors in awskms and gcpkms ([#469](https://github.com/eventsalsa/eventsalsa/issues/469)) ([2918241](https://github.com/eventsalsa/eventsalsa/commit/29182413c851b6aa766c42dd08083f059f4d82b5))

## 0.0.1 (2026-11-19)


### ⚠ BREAKING CHANGES

* **encryption/kek:** Module path moved to eventsalsa.dev/encryption/kek/awskms requiring eventsalsa.dev/encryption v0.1.0.

### Features

* **encryption/kek:** initialize awskms submodule at eventsalsa.dev ([fae67a3](https://github.com/eventsalsa/eventsalsa/commit/fae67a303def5022bbded4cddf407e97d329e461))
