---
name: eventsalsa-go-arch-lint
addon: go-arch-lint
summary: Per-context .go-arch-lint.yml Clean Architecture & vendor boundary enforcement
description: Configure .go-arch-lint.yml (v3) descriptive per-context components and vendor allowlists across single-service or monorepo Go layouts.
---

# Clean Architecture Verification (`go-arch-lint`)

Enforce Eventsalsa's dependency invariants via `.go-arch-lint.yml` (`version: 3`, using `workdir` for monorepo services).

**Prefer descriptive per-context / per-package entries** (`ordering_domain`, `ordering_infra_persistence`, `shipments_domain`, etc.) rather than collapsing distinct bounded contexts under wildcard globs like `component/*/domain/**` or `**/domain/**`. Wildcard globs merge sibling contexts into a single `go-arch-lint` component and will **not** catch `orders/domain` importing `shipments/domain` or bypassing ACLs, whereas descriptive entries let `go-arch-lint` enforce strict per-context isolation alone.

| Component Entry (`<ctx>_<role>`) | Allowed Project Imports | Allowed External SDKs |
| :--- | :--- | :--- |
| `<ctx>_domain` (`<ctx>/domain/**`) | Own `<ctx>_domain` only | Stdlib (`spectest` in `*_test.go`; explicit value libs if configured) |
| `<ctx>_public` (`<ctx>/public/**`) | Own `<ctx>_public` | Stdlib + contract serialization (`protobuf`) |
| `<ctx>_infra_persistence` | Own `<ctx>_domain` *(never sibling infra)* | `store`, `snapshot`, `encryption`, `cqrs/persistence`, `pgx` |
| `<ctx>_infra_projections` | Own `<ctx>_domain`, own `persistence` *(codecs/types)* | `store`, `consumer`, `pgx` |
| `<ctx>_infra_reactors` | Own `<ctx>_domain`, `<ctx>_public`, own `persistence`, `projections` *(read-only)* | `store`, `consumer`, `pgx` *(read-only)*, broker SDK |
| `<ctx>_infra_subscribers` | Own `<ctx>_domain`, external `*_public` *(events)*, own `projections` *(read-only)* | `cqrs`, `cqrs/command`, `encryption/hash`, `protobuf`, `pgx` *(read-only)*, broker SDK |
| `<ctx>_infra_cqrs` | Own `<ctx>_domain`, `<ctx>_public`, own `persistence` | `cqrs`, `cqrs/persistence`, `pgx` *(query/adapters)* |
| `transport` (`http/**`, `delivery/http/**`, `grpc/**`) | `*_public` `{commands,queries}` *(never `domain`/`infra`)* | `net/http`, `cqrs/{command,query}`, `protojson`/`ogen` |
| `bootstrap` (`bootstrap/**`) | Modules' `domain`, `infra/**` *(never `http`/`net/http`)* | `pgxpool`, `store/postgres`, `snapshot/postgres`, `cqrs`, `consumer`, broker SDK, `fx` |
| `integration_test` (`integration_test/**`, `*_test.go`) | `bootstrap`, `transport`, `*_public` | `choreo`, `choreo/trace`, `testcontainers` |

Run `go-arch-lint check` (under explicit CI timeouts) with `excludeFiles: ["_test\\.go$"]` on production components so `eventsalsa.dev/choreo` remains strictly inside tests.
