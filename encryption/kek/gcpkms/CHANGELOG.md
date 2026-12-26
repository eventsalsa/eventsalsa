# Changelog

## [0.0.3](https://github.com/eventsalsa/eventsalsa/compare/encryption/kek/gcpkms/v0.0.2...encryption/kek/gcpkms/v0.0.3) (2026-12-26)


### Bug Fixes

* **deps:** bump downstream module go.mod pins to latest releases ([#691](https://github.com/eventsalsa/eventsalsa/issues/691)) ([e91a420](https://github.com/eventsalsa/eventsalsa/commit/e91a42040b34a96f83edf97ae9c875257f33db36))

## [0.0.2](https://github.com/eventsalsa/eventsalsa/compare/encryption/kek/gcpkms/v0.0.1...encryption/kek/gcpkms/v0.0.2) (2026-12-25)


### Bug Fixes

* **encryption/kek/gcpkms:** reject empty ciphertext returned by KMS Encrypt ([#463](https://github.com/eventsalsa/eventsalsa/issues/463)) ([a3605dd](https://github.com/eventsalsa/eventsalsa/commit/a3605ddfa415864958f689e3934b8461c53ef605)), refs [#378](https://github.com/eventsalsa/eventsalsa/issues/378)
* **encryption:** preserve transient and context KMS errors in awskms and gcpkms ([#469](https://github.com/eventsalsa/eventsalsa/issues/469)) ([2918241](https://github.com/eventsalsa/eventsalsa/commit/29182413c851b6aa766c42dd08083f059f4d82b5))

## 0.0.1 (2026-11-19)


### ⚠ BREAKING CHANGES

* **encryption/kek:** Module path moved to eventsalsa.dev/encryption/kek/gcpkms requiring eventsalsa.dev/encryption v0.1.0.

### Features

* **encryption/kek:** initialize gcpkms submodule at eventsalsa.dev ([d34894e](https://github.com/eventsalsa/eventsalsa/commit/d34894e9d3a869c2c24213b360c4dd3fdfd2cf44))
