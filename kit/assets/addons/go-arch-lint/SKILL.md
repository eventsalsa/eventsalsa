---
name: eventsalsa-go-arch-lint
addon: go-arch-lint
summary: Clean Architecture & bounded-context isolation in .go-arch-lint.yml (v3) with per-context domain, public, and unified infra components
description: Configure .go-arch-lint.yml (v3) Clean Architecture and Bounded Context isolation across single-service or monorepo Go layouts.
---

# Clean Architecture Verification (`go-arch-lint`)

Enforce the Clean Architecture Dependency Rule and DDD Bounded Context isolation via `.go-arch-lint.yml` (`version: 3`, placed alongside each `go.mod` root using `--project-path <dir>` / working directory in multi-module monorepos, or setting `workdir:` when `go.mod` sits at repo root).

## Dependency Rules

Declare explicit per-context components using `/` naming (`ordering/domain`, `ordering/public`, `ordering/infra`, `payments/domain`, etc.) rather than wildcard globs like `**/domain/**`. Keep each context's `<ctx>/infra` as one cohesive outer adapter layer for persistence, projections, reactors, relays, and inbound ACLs. Keep the composition root (`bootstrap`) dedicated to wiring domain and adapter components into runnable buses and daemons, leaving protocol delivery and entrypoints to `transport` and `entrypoints` (`cmd/`).

| Component | Allowed Project Imports | Allowed External SDKs |
| :--- | :--- | :--- |
| `<ctx>/domain` | Own `<ctx>/domain` *(optional tiny `shared` kernel value primitives only)* | Stdlib (`spectest` in `*_test.go`) |
| `<ctx>/public` | Own `<ctx>/public` | Stdlib + serialization (`protobuf`) |
| `<ctx>/infra` | Own `<ctx>/domain`, own `<ctx>/public`, external `*/public` *(events/contracts)* | Persistence (`store`, `snapshot`, `pgx`, `encryption`, `cqrs`), async consumers (`consumer`), `protobuf`, broker SDKs |
| `transport` | `*/public` *(commands, queries)* | Transport & codec frameworks (`net/http`, `grpc`, `cqrs/{command,query}`, `protojson`/`ogen`) |
| `bootstrap` | Modules' `*/domain`, `*/infra`, `*/public` | Lifecycle, pools & DI (`pgxpool`, `store/postgres`, `snapshot/postgres`, `cqrs`, `consumer`, broker SDK, `fx`) |
| `entrypoints` (`cmd/**`) | `bootstrap`, `transport`, `*/public` | Lifecycle/runtime flags |

Note: `excludeFiles: ["_test\\.go$"]` omits `_test.go` files (including `integration_test/`) from production dependency checks so test packages freely import `bootstrap`, `transport`, `eventsalsa.dev/choreo`, `eventsalsa.dev/spectest`, and `testcontainers-go`.

## Example Configuration

Declare `<ctx>/domain: { mayDependOn: [<ctx>/domain] }` in `deps:` when domain code imports versioned subpackages such as `<ctx>/domain/events/v1`. Omit zero-dependency stdlib components (such as a minimal `shared` kernel) from `deps:` under `allow.depOnAnyVendor: false` rather than declaring an empty `mayDependOn: []` rule. Keep `*/public` in `deps:` whenever generated `*.pb.go` contracts import `google.golang.org/protobuf`.

```yaml
version: 3
allow:
  depOnAnyVendor: false
excludeFiles:
  - _test\.go$

components:
  ordering/domain: { in: internal/ordering/domain/** }
  ordering/public: { in: internal/ordering/public/** }
  ordering/infra:  { in: internal/ordering/infra/** }
  payments/domain: { in: internal/payments/domain/** }
  payments/public: { in: internal/payments/public/** }
  payments/infra:  { in: internal/payments/infra/** }
  transport:       { in: http/** }
  bootstrap:       { in: bootstrap/** }
  entrypoints:     { in: cmd/** }

deps:
  ordering/domain:
    mayDependOn: [ordering/domain]
  payments/domain:
    mayDependOn: [payments/domain]
  ordering/public:
    anyVendorDeps: true # narrow with vendors: + canUse: in strict repos
  payments/public:
    anyVendorDeps: true
  ordering/infra:
    mayDependOn: [ordering/domain, ordering/public, payments/public]
    anyVendorDeps: true
  payments/infra:
    mayDependOn: [payments/domain, payments/public, ordering/public]
    anyVendorDeps: true
  transport:
    mayDependOn: [ordering/public, payments/public]
    anyVendorDeps: true
  bootstrap:
    mayDependOn:
      - ordering/domain
      - ordering/public
      - ordering/infra
      - payments/domain
      - payments/public
      - payments/infra
    anyVendorDeps: true
  entrypoints:
    mayDependOn: [bootstrap, transport, ordering/public, payments/public]
    anyVendorDeps: true
```

Run `go-arch-lint check` locally and in CI.
