---
name: eventsalsa-boundaries
description: Interpret bounded-context isolation into layout-neutral .go-arch-lint.yml rules, canonical <ctx>/infra subpackages, one-concept-per-file cohesion, and runnable cmd/ entrypoints.
---

# Architecture Boundaries & Package Cohesion (`eventsalsa-boundaries`)

Single owner of the Go code-structure interpretation for `context` autonomy, static dependency rules (`.go-arch-lint.yml`, `version: 3`), canonical `<ctx>/infra/` subpackages, and file cohesion. For incremental cleanup of existing stacked files or misplaced code, follow `eventsalsa-refactoring`.

## 1. Dependency Direction

| Component | Allowed Project Imports | External Scope |
| :--- | :--- | :--- |
| `<ctx>/domain` | Own `<ctx>/domain` *(optional tiny `shared` kernel primitives only)* | Stdlib (`spectest` in `*_test.go`) |
| `<ctx>/public` | Own `<ctx>/public` | Stdlib + serialization |
| `platform` *(recommended when multiple BCs share technical plumbing)* | Own `platform` | Broker, middleware, observability, crypto, serialization SDKs *(zero business logic)* |
| `<ctx>/infra` | Own `<ctx>/domain`, own `<ctx>/public`, peer `*/public` contracts, `platform` | Persistence, consumers, crypto, serialization, broker/gateway SDKs |
| `delivery` | `*/public` contracts, `platform` | Transport/codec frameworks, `cqrs/{command,query}` |
| `config` | *(none)* | Stdlib or narrow env parser *(runtime env parsing only; see `eventsalsa-runtime-config`)* |
| `bootstrap` | `*/domain`, `*/infra`, `*/public`, `platform`, `config` | Pools, DI, lifecycle, brokers |
| `entrypoints` (`cmd/**`) | `bootstrap`, `delivery`, `*/public`, `config` | Runtime flags & signal lifecycle |

- **Enforcement:** Place `.go-arch-lint.yml` (`version: 3`) beside each `go.mod` with explicit anchored per-context components (`<ctx>/public/**` vs `<ctx>/infra/**`—never `**/domain/**` or `**/public/**` globs, so `<ctx>/infra/public/` is never confused with `<ctx>/public/`), `excludeFiles: [_test\.go$]`, self-dependencies for nested packages (`domain` → `events/vN`, `infra` → sibling subpackages), and explicit entries for embedded `migrations/` packages. Omit zero-dep stdlib kernels from `deps:` (empty `mayDependOn: []` is invalid). Keep `delivery` layout-neutral (avoid exporting a root `http/` package). Anchor `//go:generate` inside owning packages rather than unattached root `gen.go` files.
- **CQRS boundary:** Drive `delivery/` exclusively through `command.Bus` and `query.Bus`, and keep `public/` strictly to contracts (commands, queries, events, compact sentinel errors)—never stateful CRUD service interfaces that bypass invariants, concurrency control, or tracing.
- **Runnable workers:** `bootstrap/` wires pools, shared broker connections, routers, forwarders, and event-store daemons with graceful shutdown hooks; runnable `cmd/` entrypoints (unified server or dedicated worker) own signal handling, start supervised loops, and trigger graceful drain and resource close on shutdown.

## 2. Canonical `<ctx>/infra/` Subpackages

Keep `.go-arch-lint.yml` coarse at `<ctx>/infra/**`, and preserve one-way internal hygiene—**`persistence/` never imports `commands/`, `public/`, `projections/`, `reactors/`, `subscribers/`, or `messaging/`**:

- `persistence/`: stores, snapshot adapters, `eventmap-gen` codecs, `StateRepository`, write-side operational tables (such as `*_reservations`, `*_claims`, `*_refs`, or lookup tables), DB schema, and crypto helpers (extract `crypto/` only if shared with `gateways/` or `messaging/`).
- `commands/`: unversioned domain command handlers (`place_order.go`: `command.Handler[domain.PlaceOrder]`) and shared `errors.go` (`ErrorClassifierMiddleware`); policy-only commands live solely here.
- `public/commands/vN/` & `public/queries/vN/`: versioned command and query handlers mirroring `<ctx>/public/{commands,queries}/vN/` (command/query handlers only—outbound event-to-contract publishing stays in `reactors/` / `messaging/`).
- `projections/`: flat package of lightweight, disposable inline and async read-model updaters using Day-0 versioned file and struct suffixes (e.g., `order_summaries_v1.go` / `OrderSummariesV1`, adding `order_summaries_v2.go` / `OrderSummariesV2` for side-by-side rebuilds/cutovers).
- `reactors/`: event-store reactive handlers and outbound contract relays (event-sourced contexts only).
- `subscribers/`: inbound broker message handlers (cross-context Inbound ACLs and intra-context broker-routed policies).
- `messaging/`: BC-local messaging wiring—internal subject/topic constants, payload codecs/encoders, outbox forwarders, and BC router/handler registration (extracting shared broker Pub/Sub wrappers, raw-binary marshalers, header sanitization, and canonical envelope/OTel/DLQ/decrypt middleware into `platform/messaging/` is recommended when multiple bounded contexts share messaging plumbing).
- `gateways/`: outbound ACL clients for third-party systems (transports injected from `bootstrap`). Inbound webhooks belong in `delivery/`, not `<ctx>/infra/`.

## 3. File Cohesion (`Package != Single File`)

- **One cohesive concept per file:** Regardless of line count, give each distinct command handler, query handler, projection (e.g., `order_summaries_v1.go`), reactor, subscriber, policy, gateway, domain type, or contract its own focused file—including across `infra/commands/`, `infra/public/commands/vN/`, and `infra/public/queries/vN/` (no `commands.go`, `queries.go`, or `projections.go` catch-alls). Keep composition/registration files limited to wiring references.
- **Domain, delivery, composition & tests:** Separate versioned events under `domain/events/vN/`, endpoints/auth/error-mapping in `delivery/`, pools/buses/workers/modules in `bootstrap/`, and flat `integration_test/` business-flow suites (see `eventsalsa-testing`).
- **Reference template:** Read [`references/go-arch-lint.md`](references/go-arch-lint.md) for a `.go-arch-lint.yml` (`version: 3`) template and `<ctx>/infra/` directory tree.
