---
name: eventsalsa-go-arch-lint
addon: go-arch-lint
summary: Strict .go-arch-lint.yml component & vendor allowlist matrix complementing forge check-arch
description: Deep package & vendor allowlist rules via .go-arch-lint.yml complementing forge check-arch.
---

# Optional Add-On: Deep Package & Vendor Allowlists with `go-arch-lint` (`go-arch-lint`)

Pair `forge check-arch` (which enforces `FORGE001`–`FORGE008` across Clean Architecture and transactional safety rules) with a granular `.go-arch-lint.yml` matrix when teams want strict per-vendor and sub-package import allowlists.

## 1. Complementing `forge check-arch`

Configure `components` and `vendors` in `.go-arch-lint.yml` (`version: 3`) matching Eventsalsa's module boundaries:

| Component / Layer | Allowed Project Deps | Allowed Third-Party / SDK Vendors |
| :--- | :--- | :--- |
| `domain` (`internal/*/domain/**`) | Same-module `domain/...` only | Go stdlib only (`spectest` in `*_test.go`) |
| `public` (`internal/*/public/**`) | None (or same-module `public/**`) | Go stdlib + contract serialization (`protobuf`, etc.) |
| `infra/persistence` | Own `domain/**`, `generated` | `store`, `snapshot`, `encryption`, `cqrs/persistence`, `pgx` |
| `infra/projections` | Own `domain/events`, `persistence` *(codecs/constants)* | `store`, `consumer`, `pgx` |
| `infra/reactors` | Own `domain/events`, `public/**`, `persistence` *(codecs/constants)* | `store`, `consumer`, broker SDK *(no `projections` or `pgx`)* |
| `infra/subscribers` | Own `domain`, other modules' `public/events` | `cqrs/command`, broker SDK *(no `persistence` or `pgx`)* |
| `http` | Own/other `public/{commands,queries}`, `cqrs/{command,query}` | `net/http`, `protojson` / `ogen` |
| `bootstrap` | `internal/*/infra/**`, `http` banned | `pgxpool`, `cqrs`, `consumer`, broker router |
| `integration_test` | `bootstrap`, `http`, `internal/*/public/**`, test fixtures | `choreo`, `choreo/trace`, `testcontainers` |

## 2. Execution Guardrails

- Keep `go-arch-lint` optional and additive; always run `forge check-arch -dir .` first as the canonical Eventsalsa architectural gate.
- Invoke `go-arch-lint check` in CI under explicit timeouts alongside `forge check-arch`.
