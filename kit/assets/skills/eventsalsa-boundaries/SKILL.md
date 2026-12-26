---
name: eventsalsa-boundaries
description: .go-arch-lint.yml (v3) dependency boundaries across any layout and generic file cohesion rules preventing taxonomy-based stacking inside Go packages.
---

# Architecture Boundaries & Package Cohesion (`eventsalsa-boundaries`)

Combines static Clean Architecture enforcement (`.go-arch-lint.yml`, `version: 3`) with cohesive Go file decomposition across single-service and monorepo layouts.

## 1. Dependency Rules (`.go-arch-lint.yml`, `version: 3`)

Place `.go-arch-lint.yml` alongside each `go.mod` root (using `--project-path <dir>` in multi-module repos, or `workdir:` when `go.mod` sits at repo root). Declare explicit per-context components (`ordering/domain`, `ordering/public`, `ordering/infra`, etc.) rather than wildcard globs like `**/domain/**`, keeping each `<ctx>/infra` as one outer adapter layer.

| Component | Allowed Project Imports | Allowed External SDKs |
| :--- | :--- | :--- |
| `<ctx>/domain` | Own `<ctx>/domain` *(optional tiny `shared` kernel primitives only)* | Stdlib (`spectest` in `*_test.go`) |
| `<ctx>/public` | Own `<ctx>/public` | Stdlib + serialization (e.g., `protobuf`) |
| `<ctx>/infra` | Own `<ctx>/domain`, own `<ctx>/public`, external `*/public` *(events/contracts)* | Persistence (`store`, `snapshot`, `pgx`, `encryption`, `cqrs`), async consumers (`consumer`), serialization (e.g., `protobuf`), broker SDKs |
| `delivery` | `*/public` *(commands, queries, errors)* | Transport & codec frameworks (e.g., `net/http`, `grpc`, `cqrs/{command,query}`, `protojson`/`ogen`) |
| `bootstrap` | Modules' `*/domain`, `*/infra`, `*/public` | Lifecycle, pools & DI (e.g., `pgxpool`, `store/postgres`, `snapshot/postgres`, `cqrs`, `consumer`, broker SDK, `fx`) |
| `entrypoints` (`cmd/**`) | `bootstrap`, `delivery`, `*/public` | Lifecycle/runtime flags |

- **Worker entrypoints (`cmd/worker` or unified `cmd/server`):** Every service using a Watermill `forwarder`/`Router` or `consumer.Daemon` must expose a runnable `cmd/` entrypoint (dedicated `cmd/worker` alongside `cmd/server`, or unified `cmd/server` with explicit graceful lifecycle/mode flags documented in `specs/**/infra.md`) so background workers are never left unwired in `bootstrap/`.

- **Test isolation (`excludeFiles: ["_test\\.go$"]`):** Keeps `_test.go` files (including `integration_test/`) free to import `bootstrap`, `delivery`, `eventsalsa.dev/choreo`, `eventsalsa.dev/spectest`, and `testcontainers-go` while keeping production code clean.
- **Subpackages & zero-dep kernels:** Declare self-dependencies in `deps:` when packages import their own subpackages—both `<ctx>/domain: { mayDependOn: [<ctx>/domain] }` (for versioned `<ctx>/domain/events/v1`) and `<ctx>/infra: { mayDependOn: [<ctx>/infra, ...] }` (so sibling subpackages `cqrs`, `projections`, `reactors`, `subscribers`, `messaging`, and `gateways` can import `<ctx>/infra/persistence` or shared infra helpers). Omit zero-dependency stdlib components (such as a minimal `shared` kernel) from `deps:` under `allow.depOnAnyVendor: false` rather than declaring an empty `mayDependOn: []` entry, which `go-arch-lint` v3 rejects. Keep `*/public` in `deps:` whenever generated `*.pb.go` contracts import `google.golang.org/protobuf`.
- **Embedded migrations & `//go:generate` anchors:** Declare an explicit component entry in `.go-arch-lint.yml` for embedded `migrations/` packages. Avoid unattached module-root `gen.go` files (rejected by `go-arch-lint`); place `//go:generate` directives inside owning packages (for example `public/events/` or `infra/persistence/`).
- **Delivery error mapping & outward opacity:** Keep `<ctx>/public/errors.go` as a compact stdlib-only BC Go error contract translated in `<ctx>/infra/cqrs` via `command.ErrorClassifierMiddleware`, preferring coarse public boundary sentinels over 1:1 clones of every internal domain error, and map them in `delivery/` rather than importing `<ctx>/domain` or `cqrs/persistence`. Delivery and external ingress adapters act as trust boundaries that collapse internal auth, credential/signature, tenant, and lookup failure distinctions into uniform, non-disclosing external responses rather than leaking internal error taxonomy across untrusted edges.
- **CQRS boundary for driving adapters and `public/`:** Route driving adapters (`delivery/`) through `command.Bus` and `query.Bus`, and keep cross-context `public/` packages scoped to contracts (commands, queries, events, and sentinel errors) rather than stateful service interfaces. Calling infrastructure services directly from `delivery/` or exposing CRUD ports across contexts bypasses business invariants, concurrency control, authorization boundaries, and choreography tracing. Model operational state through commands and queries whenever it carries lifecycle or invariants; keep purely technical edge concerns (such as transport authentication or request middleware) inside `delivery/` or `bootstrap/`.
- **Layout-neutral delivery path:** Point `delivery` at whichever package path holds transport adapters (for example `internal/delivery/**`, avoiding exporting a module-root `http/` package that shadows `net/http` conceptually).

```yaml
version: 3
allow: { depOnAnyVendor: false }
excludeFiles: [_test\.go$]

components:
  ordering/domain: { in: internal/ordering/domain/** }
  ordering/public: { in: internal/ordering/public/** }
  ordering/infra:  { in: internal/ordering/infra/** }
  payments/domain: { in: internal/payments/domain/** }
  payments/public: { in: internal/payments/public/** }
  payments/infra:  { in: internal/payments/infra/** }
  delivery:        { in: <delivery-adapters-path>/** }
  bootstrap:       { in: internal/bootstrap/** }
  entrypoints:     { in: cmd/** }

deps:
  ordering/domain: { mayDependOn: [ordering/domain] }
  payments/domain: { mayDependOn: [payments/domain] }
  ordering/public: { anyVendorDeps: true } # narrow with vendors: + canUse: in strict repos
  payments/public: { anyVendorDeps: true }
  ordering/infra:  { mayDependOn: [ordering/infra, ordering/domain, ordering/public, payments/public], anyVendorDeps: true }
  payments/infra:  { mayDependOn: [payments/infra, payments/domain, payments/public, ordering/public], anyVendorDeps: true }
  delivery:        { mayDependOn: [ordering/public, payments/public], anyVendorDeps: true }
  bootstrap:       { mayDependOn: [ordering/domain, ordering/public, ordering/infra, payments/domain, payments/public, payments/infra], anyVendorDeps: true }
  entrypoints:     { mayDependOn: [bootstrap, delivery, ordering/public, payments/public], anyVendorDeps: true }
```

Run `go-arch-lint check` locally and in CI.

## 2. File Cohesion & Anti-Stacking Rule (`Package != Single File`)

A Go package groups related boundaries; it does **not** mean stacking every item of the same technical kind into one catch-all file. **Avoid grouping by technical taxonomy**—keep shared package foundations thin and split independent units into cohesive single-purpose files. When modifying existing stacked files or misplaced subpackages (e.g., projections or handlers sitting inside `persistence/`), follow `eventsalsa-refactoring` to decompose and relocate them safely:

- **One cohesive concept per file:** Regardless of line count, give each distinct behavioral unit (handler, adapter, projection, reactor, policy, domain type, or contract) its own focused file, keeping composition/registration files limited to wiring references together. Stacking unrelated units into catch-all files obscures boundaries, causes avoidable merge conflicts, and gradually turns small files into monoliths.

- **`<ctx>/domain/` & `events/vN/`:** Keep aggregate state/evolution, exported sentinels, individual command decision flows, individual domain policies, and individual versioned event structs under `events/vN/` in separate focused files.
- **`<ctx>/public/`:** Separate independent public command, query, and integration contract definitions and versioned topic constants into focused files. When `proto-buf` is active, generate all three (`commands`, `queries`, `events`) from `.proto` under `contracts/protos/<ctx>/{commands,queries,events}/v1/` into `<ctx>/public/{commands,queries,events}/v1/` (relying on `.proto` package versioning `.v1`/`.v2` without redundant `V1`/`V2` message suffixes; vanilla Go structs across all three only when `proto-buf` is not active, no accidental hybrid). Keep internal policy-only commands out of `public/commands/`, and reserve `topics.go` (`public/topics.go` or `public/events/vN/topics.go`) strictly for published cross-BC integration contract topics (internal command and DLQ topics stay in `<ctx>/infra/messaging/`).
- **`<ctx>/infra/`:** Separate responsibilities across the canonical subpackages below (keep `.go-arch-lint.yml` coarse at `<ctx>/infra/**`, and enforce one-way internal hygiene: `persistence/` never imports `cqrs/`, `reactors/`, `subscribers/`, or `messaging/`; inbound external webhooks stay outside `<ctx>/infra/` in delivery adapters):

```text
<ctx>/infra/
├── persistence/    # store/snapshot adapters, eventmap-gen, StateRepository, schema, DB codecs (+ encryption helpers; crypto/ only if shared)
├── cqrs/           # handlers, error classifier, */public -> domain adapters (not acl/ or inbound/; intra-BC policies dispatch domain commands directly)
├── projections/    # inline cqrspostgres.Projection + async Tx/DetachedProjection (WithStartFromBeginning); SQL queries if SQL-heavy
├── reactors/       # eventsalsa/consumer Reactor/TxReactor only (event-sourced policy drivers, relays, external callers; WithStartFromHead)
├── subscribers/    # broker/Watermill *message.Message inbound handlers (cross-BC Inbound ACLs + intra-BC policy handlers)
├── messaging/      # broker/Watermill Router, outbox encoders, retry/poison middleware, SQL outbox forwarder & schema adapter (injected via bootstrap)
└── gateways/       # Outbound ACL clients for third-party HTTP/gRPC/SDKs (transports injected via bootstrap)
```

- **Delivery adapters:** Organize endpoints (including authenticated webhook Inbound ACL handlers) by API resource or component alongside dedicated auth/authorization middleware and error-mapping files, delegating directly through `*/public` contracts and wired buses.
- **Composition root (`bootstrap/`):** Split bus construction, persistence pools, consumers/routers, and module wiring into cohesive files rather than one monolithic wiring file.
- **Flat integration suites (`integration_test/`):** Keep black-box integration tests in **one flat package** with one shared container/database fixture file (`TestMain` and shared helpers) so Go compiles and runs suites as one binary, organized into focused suite files per API component/endpoint group or cohesive command/query capability (never one omnibus suite file).
