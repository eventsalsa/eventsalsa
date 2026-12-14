---
name: eventsalsa-go-arch-lint
addon: go-arch-lint
summary: Strict .go-arch-lint.yml module & vendor allowlist matrix complementing forge check-arch
description: Configure granular .go-arch-lint.yml component and vendor allowlists alongside forge check-arch.
---

# Granular Dependency Matrix (`go-arch-lint`)

Enable when pairing `forge check-arch` (`FORGE001`–`FORGE006`) with strict per-package vendor allowlists in `.go-arch-lint.yml` (`version: 3`).

| Layer | Allowed Project Imports | Allowed External SDKs |
| :--- | :--- | :--- |
| `domain` (`internal/*/domain/**`) | Own `domain/...` only | Stdlib (`spectest` in `*_test.go`) |
| `public` (`internal/*/public/**`) | Own `public/**` | Stdlib + contract serialization (`protobuf`) |
| `infra/persistence` | Own `domain/**` | `store`, `snapshot`, `encryption`, `cqrs/persistence`, `pgx` |
| `infra/projections` | Own `domain/**`, `persistence` *(codecs/types)* | `store`, `consumer`, `pgx` |
| `infra/reactors` | Own `domain/**`, `public/**`, `persistence` *(codecs)*, `projections` *(read-only lookups if needed)* | `store`, `consumer`, `pgx` *(read-only)*, broker SDK |
| `infra/subscribers` | Own `domain`, other modules' `public/events`, `projections` *(read-only)* | `cqrs`, `cqrs/command`, `encryption/hash`, `protobuf`, `pgx` *(read-only)*, broker SDK |
| `infra/cqrs` | Own `domain`, `public/**`, `persistence` | `cqrs`, `cqrs/persistence`, `pgx` *(query/adapters)* |
| `http` / `grpc` | Own/other `public/{commands,queries}` | `net/http`, `cqrs/{command,query}`, `protojson`/`ogen` |
| `bootstrap` | `internal/*/domain`, `internal/*/infra/**` *(no `http/`)* | `pgxpool`, `store/postgres`, `snapshot/postgres`, `cqrs`, `consumer`, broker SDK |
| `integration_test` | `bootstrap`, `http`, `public/**` | `choreo`, `choreo/trace`, `testcontainers` |

Run `forge check-arch -dir .` before `go-arch-lint check` (under explicit CI timeouts).
