---
name: eventsalsa-go-arch-lint
addon: go-arch-lint
summary: Layout-flexible .go-arch-lint.yml Clean Architecture & vendor boundary enforcement
description: Configure .go-arch-lint.yml (v3) component and vendor allowlists across single-service or monorepo Go layouts.
---

# Clean Architecture Verification (`go-arch-lint`)

Enforce Eventsalsa's dependency invariants via `.go-arch-lint.yml` (`version: 3`, using `workdir` for monorepo services). Adapt component paths below to match your repository's chosen layout (e.g., `internal/<mod>/**`, `internal/component/<ctx>/**`, `internal/delivery/http/**`).

| Role (Example Path) | Allowed Project Imports | Allowed External SDKs |
| :--- | :--- | :--- |
| `domain` (`**/domain/**`) | Own `domain/...` only | Stdlib (`spectest` in `*_test.go`; explicit value libs if configured) |
| `public` (`**/public/**`) | Own `public/**` | Stdlib + contract serialization (`protobuf`) |
| `persistence` (`**/infra/persistence/**`) | Own `domain/**` *(never sibling infra)* | `store`, `snapshot`, `encryption`, `cqrs/persistence`, `pgx` |
| `projections` (`**/infra/projections/**`) | Own `domain/**`, `persistence` *(codecs/types)* | `store`, `consumer`, `pgx` |
| `reactors` (`**/infra/reactors/**`) | Own `domain/**`, `public/**`, `persistence` *(codecs)*, `projections` *(read-only)* | `store`, `consumer`, `pgx` *(read-only)*, broker SDK |
| `subscribers` (`**/infra/subscribers/**`) | Own `domain`, external `public/events`, `projections` *(read-only)* | `cqrs`, `cqrs/command`, `encryption/hash`, `protobuf`, `pgx` *(read-only)*, broker SDK |
| `cqrs` (`**/infra/cqrs/**`) | Own `domain`, `public/**`, `persistence` | `cqrs`, `cqrs/persistence`, `pgx` *(query/adapters)* |
| `transport` (`http/**`, `**/delivery/http/**`, `grpc/**`) | `public/{commands,queries}` *(never `domain`/`infra`)* | `net/http`, `cqrs/{command,query}`, `protojson`/`ogen` |
| `bootstrap` (`bootstrap/**`, `**/bootstrap/**`) | Modules' `domain`, `infra/**` *(never `http`/`net/http`)* | `pgxpool`, `store/postgres`, `snapshot/postgres`, `cqrs`, `consumer`, broker SDK |
| `integration_test` (`integration_test/**`, `*_test.go`) | `bootstrap`, `transport`, `public/**` | `choreo`, `choreo/trace`, `testcontainers` |

Run `go-arch-lint check` (under explicit CI timeouts) with `excludeFiles: ["_test\\.go$"]` on production components so `eventsalsa.dev/choreo` remains strictly inside tests.
