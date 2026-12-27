# Changelog

## [0.0.3](https://github.com/eventsalsa/eventsalsa/compare/dlq/v0.0.2...dlq/v0.0.3) (2026-12-27)


### Features

* **dlq:** add extensible ErrorClass type with standard constants ([e63a29b](https://github.com/eventsalsa/eventsalsa/commit/e63a29b813d4038bdfa1b3207bd8803d40e608a0))

## [0.0.2](https://github.com/eventsalsa/eventsalsa/compare/dlq/v0.0.1...dlq/v0.0.2) (2026-12-27)


### Bug Fixes

* **dlq/migrate-gen:** reject unexpected positional CLI arguments ([d13ece3](https://github.com/eventsalsa/eventsalsa/commit/d13ece321f1172953e4f3b85d72ffd106dde4872))
* **dlq/migrations:** fold unquoted mixed-case identifiers in pg_partman and schema DDL ([a8b6015](https://github.com/eventsalsa/eventsalsa/commit/a8b6015c26512ce2a933c5b3b2c72183d5602425))
* **dlq/migrations:** reject incompatible retention and partman-maintenance options ([fff28a5](https://github.com/eventsalsa/eventsalsa/commit/fff28a501392557e29d1c4f3d8038f02f30d9495))
* **dlq/migrations:** write generated migration files atomically ([95d9f9f](https://github.com/eventsalsa/eventsalsa/commit/95d9f9fb3676f386a8e9f48fe5deeef1cf681837))
* **dlq/pgident:** reject PostgreSQL reserved keywords in unquoted identifiers ([0dfe1e7](https://github.com/eventsalsa/eventsalsa/commit/0dfe1e7e87be46a4d094f8d9a9e13ef9f36a2024))
* **dlq/postgres:** add FOR UPDATE SKIP LOCKED to PurgeArchive batch query ([6629239](https://github.com/eventsalsa/eventsalsa/commit/6629239598265a3bb4e85bbd542f7921582892c0))
* **dlq/postgres:** bound sanitizeErrorText allocations to 16 KiB ([39fce6b](https://github.com/eventsalsa/eventsalsa/commit/39fce6bc79568720dac7d9535a3b3811d4baf9d5))
* **dlq/postgres:** guard all BeginTx call sites against nil transactions ([97287c4](https://github.com/eventsalsa/eventsalsa/commit/97287c4169db6b05876309b65933d0dbb619c43d))
* **dlq:** clone ParentID per observer in MultiObserver ([eaeff78](https://github.com/eventsalsa/eventsalsa/commit/eaeff785fd5987db2d52ff668d02964287213fd7))
* **dlq:** reject equivalent public-qualified and case-folded table names ([3d02cdf](https://github.com/eventsalsa/eventsalsa/commit/3d02cdf7d577043a1ed2e7e8654d5ef3ad28fbf2))

## 0.0.1 (2026-12-27)


### Features

* **dlq:** add standalone eventsalsa.dev/dlq module ([#760](https://github.com/eventsalsa/eventsalsa/issues/760)) ([6160a65](https://github.com/eventsalsa/eventsalsa/commit/6160a65f75c83db53872f0b3112ccd1ff63ada04))
