---
name: eventsalsa-architecture
description: Clean Architecture package layout, single-responsibility file granularity, transactional boundaries (FORGE001-FORGE008), bootstrap DI vs thin transport, and forge check-arch verification.
---

# Eventsalsa Clean Architecture Guide

When designing or refactoring an `eventsalsa` Go service, keep Clean Architecture and transactional safety boundaries enforceable by AST static analysis (`forge check-arch`) and enforce single-responsibility file granularity.

## Package & File Granularity Structure (Anti-Stacking)

```text
service/
├── specs/                        # .choreo specifications (single file, specs/, or internal/<m>/*.choreo)
├── internal/<module>/
│   ├── domain/
│   │   ├── <aggregate>.go        # State, statuses, Initial*(streamID), Evolve*
│   │   ├── errors.go             # Plain sentinel errors
│   │   ├── <command>.go          # Command struct + Decide* (one per file)
│   │   ├── <policy>.go           # Domain policy (one per file)
│   │   └── events/
│   │       ├── v1/<event>.go     # Immutable frozen v1 event structs (one per file)
│   │       └── v2/<event>.go     # Evolved v2 event structs (same struct name in package v2)
│   ├── public/                   # Published commands, queries, integration events + topics/status constants
│   └── infra/
│       ├── persistence/          # store.go, upcast.go, generated/, migrations/
│       ├── projections/          # Inline or async deterministic read-model Projectors
│       ├── reactors/             # Async side-effecting consumer Reactors / outbound relays
│       ├── subscribers/          # One Inbound ACL file per external integration event
│       ├── messaging/            # Broker topic routing
│       └── cqrs/                 # One command/query handler per file
├── http/                         # Split auth.go, router.go, response.go, and per-resource <resource>.go
├── bootstrap/                    # Split app.go, config.go, rejections.go, consumers.go, messaging.go
└── integration_test/             # Split helpers_test.go, trace_wiring_test.go, spec_conformance_test.go, scenarios_test.go, upcasting_test.go
```

## Enforced Rules (`FORGE001`–`FORGE008`)

| Code | Rule | Constraint |
| :--- | :--- | :--- |
| `FORGE001` | `domain-purity` | `internal/<mod>/domain/**` imports only Go stdlib and `<module>/internal/<mod>/domain/**` (`*_test.go` may import `eventsalsa.dev/spectest`). |
| `FORGE002` | `cross-module-boundary` | `internal/<modA>/**` may import `<module>/internal/<modB>/public/events/**` only—never `domain` or `infra` across modules. |
| `FORGE003` | `bootstrap-transport-separation` | `bootstrap/**` must not import `net/http` or `<module>/http/**`. |
| `FORGE004` | `transport-encapsulation` | `http/**` and `grpc/**` enforce real edge auth (`401`/`403` before `command.Bus`, zero `X-Test-Actor` bypasses) and must not import `internal/<mod>/domain/**` or `internal/<mod>/infra/**`. |
| `FORGE005` | `choreo-isolation` | Non-test production files (outside `integration_test/` and `*_test.go`) must not import `eventsalsa.dev/choreo/**`. |
| `FORGE006` | `persistence-isolation` | `internal/<mod>/infra/persistence/**` must not import sibling `projections`, `reactors`, `messaging`, or `subscribers`. |
| `FORGE007` | `subscriber-tx-boundary` | `internal/<mod>/infra/subscribers/**` (non-test) must not import `infra/persistence`, `infra/projections`, `infra/reactors`, `store`, `consumer`, `pgx`, or `database/sql`—inbound ACLs dispatch commands cleanly inside the write transaction boundary. |
| `FORGE008` | `reactor-event-boundary` | `internal/<mod>/infra/reactors/**` (non-test) must not import `infra/projections`, `pgx`, or `database/sql`—relays and reactors derive strictly from settled `PersistedEvent` records via `infra/persistence` codecs. |

## Command Error Classification & Bus Middleware Order

Never add `IsRejection()` methods to domain types. Classify exported domain sentinel errors into `command.Reject(err)` inside `bootstrap/rejections.go`. Wire command middlewares in exact order:

1. `cqrs.ObservabilityMiddleware`
2. `trace.CommandMiddleware(rec, bc, trace.WithRejectionClassifier(command.IsRejected), trace.WithActorExtractor(apphttp.ActorFromContext))` *(in `integration_test/` only via neutral `Hooks`)*
3. `classifyRejectionMiddleware`
4. `command.RetryMiddleware`

## Verification

Run `forge check-arch -dir .` after every refactor or new module.
