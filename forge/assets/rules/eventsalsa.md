# Eventsalsa Architecture & Engineering Rules

Follow these architectural, file-granularity, and domain-driven rules whenever designing or editing an `eventsalsa` Go service.

## 1. Standard Module & Single-Responsibility File Layout (Anti-Stacking)

Organize multi-module Go services cleanly with focused single-responsibility files (never stack unrelated commands, events, HTTP routes, or integration scenarios into monolithic `events.go`, `handlers.go`, or `handler.go` files):

- `specs/` (or colocated `internal/<module>/*.choreo`): Event Storming `.choreo` specifications defining external `actor` roles, modules, `public by <Actor>` commands, domain events, contracts, ACLs, projections, policies, and scenarios.
- `internal/<module>/domain/`:
  - `<aggregate>.go`: Pure Go state struct, status constants, `Initial*(streamID string) State`, and `Evolve*(state State, ev any) State`.
  - `errors.go`: Plain `errors.New(...)` rejection sentinels.
  - `<command_snake_case>.go`: One command type and its `Decide*` function per file.
  - `<policy_snake_case>.go`: One pure domain policy per file.
  - `events/v<N>/<event_snake_case>.go`: One domain event struct per file inside versioned packages (`package v1`, `package v2`, ...). Use explicit `json:"snake_case"` tags and reuse the canonical struct name across versions (never suffix `V2`).
- `internal/<module>/public/{commands,events,queries}/...`: Published transport/integration contracts owned by `<module>`, split cleanly by message/resource (`topics.go`, `status.go`, plus one contract file per message).
- `internal/<module>/infra/`:
  - `persistence/`: `store.go`, `upcast.go` (wrapping `generated.FromESEvent` to upgrade historical `v1.* -> vN.*` on read), `migrations/`, and `generated/` (`eventmap-gen -input ../../domain/events -output ./generated`).
  - `cqrs/`: One handler file per command or query (`<command_or_query>.go`).
  - `subscribers/`: One Inbound ACL file per subscribed external integration event (`<upstream_event>.go`).
  - `projections/`, `reactors/`, `messaging/`: Focused per-projection (deterministic read-model **Projectors**), per-reactor (side-effecting async **Reactors**/outbox relays), and topic-routing files.
- `http/` or `grpc/`: Top-level thin transport handlers split across `auth.go` (real credential verification + principal context), `router.go`, `response.go`, and per-resource handler files (`<resource>.go`) dispatching `cqrs/command` and `cqrs/query`.
- `bootstrap/`: Composition root split across `app.go`, `config.go`, `rejections.go`, `consumers.go`, and `messaging.go` wiring database pools, event stores, buses, and consumers (keep read-model projectors and side-effecting reactors in separate registered handlers).
- `integration_test/`: Split helper plumbing (`helpers_test.go`), trace hooks (`trace_wiring_test.go`), conformance (`spec_conformance_test.go`), end-to-end scenario tests (`scenarios_test.go`, including `401`/`403` edge rejection tests and `trace.WithActorExtractor`), and untraced historical replay/upcasting suites (`upcasting_test.go`).

## 2. Hard Architectural Boundaries

- **Pure domain:** `internal/<module>/domain` must only import Go stdlib and sibling `internal/<module>/domain/...` packages (`*_test.go` may import `eventsalsa.dev/spectest`). Never import `store`, `consumer`, `snapshot`, `cqrs`, `pgx`, `protobuf`, or other modules inside `domain`.
- **No meta-terminology in app code:** Never name domain or infrastructure types/helpers after DDD meta-concepts (such as "bounded context") in Go packages; keep meta-modeling in `.choreo` specs and `integration_test/` trace setup.
- **Cross-module isolation:** `internal/<moduleA>` may only import `internal/<moduleB>/public/events` from another module, translated through an explicit inbound ACL/subscriber. Never import another module's `domain` or `infra`.
- **Bootstrap vs. transport separation:** `bootstrap/` must not import `net/http` or top-level `http/`.
- **Thin transport & real edge auth:** `http/` and `grpc/` must not import `internal/<module>/domain` or `internal/<module>/infra`. Commands are always the root of business flows. Verify real credentials at the edge, attach an app-owned principal to `context.Context`, and enforce `401`/`403` before `command.Bus`—never accept test-only bypass headers (e.g. `X-Test-Actor`) in production transport code.
- **Domain & audit actor boundary:** Keep domain packages free of shared-kernel `Principal` types and leave automated reactions as `policy` blocks (not a hardcoded `"TheSystem"` actor). If a domain rule needs caller identity, map it explicitly in `infra/cqrs/` into a context-local domain command field; for persistence audit logs without changing domain schemas, inspect `ctx` inside `EventCodec.Encode(ctx, ...)`.
- **No infra classification methods in domain:** Keep domain rejections as plain sentinel `errors.New(...)` variables and classify them into `command.Reject(err)` inside `bootstrap/` bus middleware.
- **Test-only choreography tracing:** Production packages (`internal/`, `bootstrap/`, `http/`, `cmd/`) must never import `eventsalsa.dev/choreo`. Attach `choreo` / `choreo/trace` (including `trace.WithActorExtractor`) exclusively inside `integration_test/`.
- **Single atomic write boundary (Tx safety):** Persistent state changes commit atomically through `cqrspostgres` command transactions (`Decide*` + same-`pgx.Tx` inline projections) or `consumer` read-model projections (`infra/projections/`). Transport layers (`http/`, `grpc/`) and Inbound ACLs (`infra/subscribers/`) remain stateless `command.Bus` translators free of persistence or database imports (`FORGE007`); facts needed across messages or downstream events enter through commands and settle inside the event stream.
- **Self-contained event derivation:** Domain events carry every attribute required by that module's projections and outbound contracts (`v1 -> v(N+1)` + upcasting rather than looking up auxiliary SQL tables). Projectors (`infra/projections/`) and async relays/reactors (`infra/reactors/`) derive strictly from settled `store.PersistedEvent` records (`DecodeEvent`), keeping `infra/reactors/` free of `infra/projections` and SQL imports (`FORGE008`).
- **Single-version domain evolution:** `domain.Evolve*`, inline projections, and outbox relays consume only the latest `vN` struct for evolved domain events; historical `v1 -> vN` schema upgrades live strictly inside `infra/persistence/upcast.go` (and `snapshot.Upcasters` when snapshotting).

## 3. Verification Gates Before Finishing Any Change

1. `choreo fmt -w <specs>` and `choreo lint -strict <specs>` pass with zero errors.
2. Pure domain unit tests (`eventsalsa.dev/spectest`) pass.
3. `forge check-arch` reports zero architecture or transactional boundary violations (`FORGE001`–`FORGE008`).
4. Integration tests pass (including clean event-log replay / projection rebuilds in `upcasting_test.go`); when traces are exported via `CHOREO_TRACE_OUT`, `choreo verify -spec <specs> -trace <trace.json>` confirms live behavior matches the `.choreo` spec.
