---
name: eventsalsa-package-layout
addon: package-layout
summary: Single-responsibility file decomposition, cohesive infra adapters, and domain-named integration suites
description: Organize domain, infrastructure, delivery, and integration test packages into cohesive single-responsibility Go files aligned with bounded-context capabilities.
---

# Package & File Decomposition (`eventsalsa-package-layout`)

Keep bounded contexts navigable and merge-friendly by organizing Go code into cohesive, single-responsibility files aligned with capabilities rather than collapsing unrelated concerns into monolithic catch-all files.

## 1. Domain & Delivery File Separation

- **Focused domain files (`<context>/domain`):** Keep aggregate state transitions, each cohesive command or decision flow, domain events (using `events/vN/` packages when persisting versioned schemas), exported domain error sentinels, and individual domain policies in separate, well-scoped files so edits remain localized.
- **Focused transport files (`http/`, `delivery/http/`, `grpc/`):** Organize delivery adapters by resource or endpoint group alongside separate authentication/authorization middleware and error-mapping files, delegating directly to `*/public` contracts and wired buses.

## 2. Single-Responsibility `<context>/infra` Separation

Divide infrastructure code by role rather than mixing persistence, bus registration, projections, and messaging inside one file:

- **Persistence (`persistence` or repository files):** Own aggregate loading/saving, optimistic concurrency, event encoding, and inline projection hooks—never registering `command.Bus` or `query.Bus` handlers inside persistence files.
- **CQRS handlers (`cqrs` or command/query handler files):** Bridge `*/public` contracts to domain models, translate domain rejections, and register concrete typed handlers on `command.Bus` and `query.Bus`.
- **Read models & async reactions (`projections`, `subscribers`, `messaging`):** Isolate async projectors, reactors, outbound integration relays, inbound Anti-Corruption Layers (ACLs), and router wiring into cohesive unit-per-concern files.

*(Honor the repository's existing layout conventions across domain, public, infra, transport, and composition roots without imposing one mandatory directory hierarchy.)*

## 3. Domain-Named Integration Suites

Name and organize integration and acceptance test packages and files after the **business workflows and domain capabilities** they exercise—such as reservation lifecycles, billing policies, authorization boundaries, or concurrent state updates—rather than internal test harnesses or technical layers.
