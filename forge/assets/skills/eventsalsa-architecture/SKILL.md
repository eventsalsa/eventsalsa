---
name: eventsalsa-architecture
description: Clean Architecture package layout, dependency boundaries (FORGE001-FORGE006), bootstrap DI vs thin transport, and forge check-arch verification.
---

# Eventsalsa Clean Architecture Guide

When designing or refactoring an `eventsalsa` Go service, keep Clean Architecture boundaries enforceable by AST static analysis (`forge check-arch`).

## Package Structure

```text
service/
├── specs/                        # .choreo specifications (single file, specs/, or internal/<m>/*.choreo)
├── internal/<module>/
│   ├── domain/                   # Pure Go state, Deciders, policies, sentinel errors, domain events
│   ├── public/                   # Published command, query, and integration event contracts
│   └── infra/
│       ├── persistence/          # store.EventStore adapter, snapshot adapter, eventmap codec
│       ├── projections/          # Inline or async read-model SQL handlers
│       ├── reactors/             # Transactional relays / outbox publishers
│       ├── subscribers/          # Inbound ACLs translating external public/events -> domain policy
│       ├── messaging/            # Broker topic routing
│       └── cqrs/                 # Command/query handler registration adapters
├── http/                         # Top-level transport handlers (calls cqrs/command & cqrs/query only)
├── bootstrap/                    # Composition root (no net/http, no choreo imports)
└── integration_test/             # Entrypoint scenarios + optional choreo/trace recording
```

## Enforced Rules (`FORGE001`–`FORGE006`)

| Code | Rule | Constraint |
| :--- | :--- | :--- |
| `FORGE001` | `domain-purity` | `internal/<mod>/domain/**` imports only Go stdlib and `<module>/internal/<mod>/domain/**` (`*_test.go` may import `eventsalsa.dev/spectest`). |
| `FORGE002` | `cross-module-boundary` | `internal/<modA>/**` may import `<module>/internal/<modB>/public/events/**` only—never `domain` or `infra` across modules. |
| `FORGE003` | `bootstrap-transport-separation` | `bootstrap/**` must not import `net/http` or `<module>/http/**`. |
| `FORGE004` | `transport-encapsulation` | `http/**` and `grpc/**` must not import `internal/<mod>/domain/**` or `internal/<mod>/infra/**`. |
| `FORGE005` | `choreo-isolation` | Non-test production files (outside `integration_test/` and `*_test.go`) must not import `eventsalsa.dev/choreo/**`. |
| `FORGE006` | `persistence-isolation` | `internal/<mod>/infra/persistence/**` must not import sibling `projections`, `reactors`, `messaging`, or `subscribers`. |

## Command Error Classification

Never add `IsRejection()` methods to domain types. Classify exported domain sentinel errors into `command.Reject(err)` in a single `bootstrap` command bus middleware wrapping `command.NewBus(command.WithPassthroughErrors(), ...)`.

## Verification

Run `forge check-arch -dir .` after every refactor or new module.
