# Eventsalsa Architecture & Engineering Rules

Follow these architectural and domain-driven rules whenever designing or editing an `eventsalsa` Go service.

## 1. Standard Module & Package Layout

Organize multi-module Go services cleanly:

- `specs/` (or colocated `internal/<module>/*.choreo`): Event Storming `.choreo` specifications defining modules, commands, domain events, contracts, ACLs, projections, policies, and scenarios.
- `internal/<module>/domain/...`: Pure Go state, decider functions (`Initial*`, `Evolve*`, `Decide*`), sentinel errors, domain events, and domain policies.
- `internal/<module>/public/{commands,events,queries}/...`: Published transport/integration contracts owned by `<module>`.
- `internal/<module>/infra/{persistence,projections,reactors,subscribers,messaging,cqrs}/...`: PostgreSQL adapters, `eventmap` codecs, inline/async projections, relays, and inbound ACLs.
- `http/` or `grpc/`: Top-level thin transport handlers dispatching `cqrs/command` and `cqrs/query`.
- `bootstrap/`: Composition root wiring database pools, event stores, buses, and consumers.
- `integration_test/`: End-to-end scenarios against PostgreSQL, optionally attaching `eventsalsa.dev/choreo/trace`.

## 2. Hard Architectural Boundaries

- **Pure domain:** `internal/<module>/domain` must only import Go stdlib and sibling `internal/<module>/domain/...` packages (`*_test.go` may import `eventsalsa.dev/spectest`). Never import `store`, `consumer`, `snapshot`, `cqrs`, `pgx`, `protobuf`, or other modules inside `domain`.
- **No meta-terminology in app code:** Never name domain or infrastructure types/helpers after DDD meta-concepts (such as "bounded context") in Go packages; keep meta-modeling in `.choreo` specs and `integration_test/` trace setup.
- **Cross-module isolation:** `internal/<moduleA>` may only import `internal/<moduleB>/public/events` from another module, translated through an explicit inbound ACL/subscriber. Never import another module's `domain` or `infra`.
- **Bootstrap vs. transport separation:** `bootstrap/` must not import `net/http` or top-level `http/`.
- **Thin transport handlers:** `http/` and `grpc/` must not import `internal/<module>/domain` or `internal/<module>/infra`. Commands are always the root of business flows.
- **No infra classification methods in domain:** Keep domain rejections as plain sentinel `errors.New(...)` variables and classify them into `command.Reject(err)` inside `bootstrap/` bus middleware.
- **Test-only choreography tracing:** Production packages (`internal/`, `bootstrap/`, `http/`, `cmd/`) must never import `eventsalsa.dev/choreo`. Attach `choreo` / `choreo/trace` exclusively inside `integration_test/`.

## 3. Verification Gates Before Finishing Any Change

1. `choreo fmt -w <specs>` and `choreo lint -strict <specs>` pass with zero errors.
2. Pure domain unit tests (`eventsalsa.dev/spectest`) pass.
3. `forge check-arch` reports zero architecture violations (`FORGE001`–`FORGE006`).
4. Integration tests pass; when traces are exported via `CHOREO_TRACE_OUT`, `choreo verify -spec <specs> -trace <trace.json>` confirms live behavior matches the `.choreo` spec.
