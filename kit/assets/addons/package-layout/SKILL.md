---
name: eventsalsa-package-layout
addon: package-layout
summary: Single-responsibility layer decomposition and flat entrypoint-aligned integration suites
description: Organize domain, infrastructure, delivery, and flat entrypoint-aligned integration test suites into cohesive single-responsibility Go files.
---

# Package & File Decomposition (`eventsalsa-package-layout`)

Keep bounded contexts navigable and merge-friendly by separating architectural layers cleanly and organizing Go code into cohesive, single-responsibility files rather than collapsing unrelated concerns into monolithic catch-all files. Honor the repository's existing directory conventions across domain, public, infra, transport, and composition roots rather than forcing one rigid folder hierarchy.

## 1. Domain Core (`<context>/domain`)

Keep aggregate state transitions, individual command or decision flows, domain events (using `events/vN/` packages when persisting versioned schemas), exported domain error sentinels, and individual domain policies in separate, well-scoped files so invariants remain localized and easy to verify via `spectest`.

## 2. Single-Responsibility Infrastructure (`<context>/infra`)

Divide infrastructure code by role rather than mixing persistence, bus registration, projections, and messaging inside one file:

- **Persistence (`persistence` or repository files):** Own aggregate loading/saving, optimistic concurrency, event encoding, and inline projection hooks—never registering `command.Bus` or `query.Bus` handlers inside persistence files.
- **CQRS handlers (`cqrs` or command/query handler files):** Bridge `*/public` contracts to domain models, translate domain rejections, and register concrete typed handlers on `command.Bus` and `query.Bus`.
- **Read models, external gateways & async reactions (`projections`, `subscribers`, `messaging`):** Isolate async projectors, reactors, external gateway client adapters (Outbound ACLs), outbound integration relays, inbound contract Anti-Corruption Layers (ACLs), and router wiring into cohesive unit-per-concern files.

## 3. Delivery Adapters (`http/`, `delivery/http/`, `grpc/`)

Keep external transport adapters isolated from domain and infrastructure internals. Organize endpoints (including authenticated webhook Inbound ACL endpoints) by API resource or component alongside dedicated authentication/authorization middleware and error-mapping files, delegating directly through `*/public` contracts and wired buses.

## 4. Entrypoint-Aligned Integration Suites

Black-box integration suites exercise wired flow-activation entrypoints rather than internal domain units:

- **Single flat integration package:** Keep integration tests in one flat package (for example `integration_test/`) alongside one shared container and database setup file (`TestMain` and shared test helpers) so Go compiles and runs all suites cleanly as a single binary.
- **One concern per activation entrypoint:** Organize test files after the entrypoints they activate—one suite per API component or endpoint group (HTTP/gRPC delivery), and one suite per public CQRS command or query dispatched through `*/public` contracts on `command.Bus` and `query.Bus`.
