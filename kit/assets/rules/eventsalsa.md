# Eventsalsa Architectural Rules

Core Clean Architecture, Bounded Context, and CQRS invariants for `eventsalsa` Go services.

## 1. Clean Architecture & Bounded Context Isolation

- **Domain core (`<context>/domain`):** Depends solely on itself, the Go standard library (plus `eventsalsa.dev/spectest` in `*_test.go`), and an optional minimal Shared Kernel. Keep any Shared Kernel tiny (immutable value primitives only) and never use it to leak domain state or weaken bounded-context containment. Define business refusals as exported `errors.New(...)` sentinels classified centrally on the command bus.
- **Outer adapters (`<context>/infra`) and delivery edges:** `<context>/infra` adapters depend inward on their own context's `<context>/domain` and `<context>/public`, plus external `*/public` contracts via Anti-Corruption Layers (ACL)—never on another context's Domain or Infra. Isolate third-party external gateway clients (Outbound ACLs translating domain inputs to HTTP/gRPC/SDK calls) inside `<context>/infra`, injecting transport dependencies from `bootstrap` without exposing external SDKs to `<context>/domain`. Delivery entrypoints (HTTP, gRPC, CLI, including third-party inbound webhooks after signature verification) depend solely on `*/public` contracts and wired buses rather than `<context>/domain` or `<context>/infra`.
- **Published contracts:** Cross-context integration flows exclusively through immutable, versioned **Published Contracts** translated at Outbound and Inbound ACLs.
- **Composition root (`bootstrap`):** Instantiates and wires domain and adapter components into runnable CQRS buses and background daemons without containing business rules or owning external transport servers and routes. External delivery packages mount servers and CLI handlers over those wired buses.
- **Test tracing isolation:** Keep choreography tracing (`eventsalsa.dev/choreo`) strictly in test packages (`*_test.go`).

## 2. Tactical CQRS & Transactional Consistency

- **Write/read separation:** Mutate state exclusively via `command.Bus` (`error`) and serve presentation, API, and reporting reads via `query.Bus` (`query.Execute[R]`), mounting `query.DisallowInCommandMiddleware()` to enforce command-scope read isolation at runtime. Write paths must not invoke `query.Bus` or rely on async/presentation read models for invariants. Prefer single-aggregate invariants or async policies/compensations; for genuine set-based or cross-aggregate constraints (e.g., uniqueness, hard quotas), enforce them inside the write transaction via DB constraints, reservation tables, or same-transaction inline lookup tables. Match exact concrete types (`T` vs `*T`) across buses.
- **Single-command, single-aggregate atomicity:** Dispatch at most one command intent per delivery or inbound ACL request, committing **at most one aggregate** mutation per database transaction (alongside optional same-transaction inline projections). Coordinate multi-aggregate workflows asynchronously through committed events triggering pure domain policies that issue independent follow-up commands.
- **Edge auth & bus pipelines:** Authenticate callers and enforce authorization at the delivery edge before `command.Bus`. Order command middlewares outermost-first: `command.ObservabilityMiddleware -> command.DisallowNestedCommandMiddleware -> optional inner middlewares -> command.RetryMiddleware`, keeping rejections distinguishable via `command.IsRejected(err)`, and mount `query.ObservabilityMiddleware -> query.DisallowInCommandMiddleware` on `query.Bus` (opening read transactions explicitly inside query handlers rather than context-tx wrappers).
- **Immutable versioned contracts:** Explicitly version all public commands, queries, integration contracts, and persisted domain event schemas (`v1`, `v2`, ...), introducing new versions side-by-side rather than mutating released schemas in place.

## 3. Tactical Definition vs. Implementation Interpretation

- Keep tactical modeling (aggregates, commands, events, domain policies, external systems, read models, published contracts, ACLs) decoupled from persistence, transport, and messaging mechanics. Express aggregate decisions cleanly with `Decider` (`eventsalsa.dev/cqrs/persistence`), choosing **Event Sourcing** when full audit history, temporal replay, or append-only event streams are needed, and **State-Based CQRS** (`StateRepository`, relational tables, transactional outbox) when current relational state suffices. Implement external systems through injected `<context>/infra` gateway adapters (Outbound ACLs) and authenticated webhook delivery endpoints (Inbound ACLs). Baseline skills and enabled add-ons specify how those tactical elements map to each Go stack.

## 4. Baseline Verification Gates

1. `gofmt -l .` returns empty output and `go vet ./...` passes.
2. `go test -race -count=1 ./...` passes.
3. `go-arch-lint check` passes when `.go-arch-lint.yml` is configured.
4. `eventsalsa check-events -dir . [-against main] [-discovery auto|eventmap-gen]` passes when domain events exist (use `-discovery eventmap-gen` for `eventmap-gen`-only discovery), and `eventsalsa check-specs -dir . [-level strict|loose]` passes when a `specs/` bundle exists.
5. Deterministic generated Go code (such as event codecs, contract stubs, and transport servers) is anchored in committed, idempotent `//go:generate` directives inside the owning package (or module root when regenerating shared multi-context contracts)—using module-pinned `go run` / `go tool` invocations or repo-pinned schemas/configs—and kept synchronized via `go generate ./...` whenever schemas or specs change. Run one-off timestamped SQL migration generators manually rather than under `//go:generate`.
