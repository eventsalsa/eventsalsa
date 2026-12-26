# Eventsalsa Architectural Rules

Core Clean Architecture, Bounded Context, and CQRS invariants for `eventsalsa` Go services.

## 1. Clean Architecture & Bounded Context Isolation

- **Domain core (`<context>/domain`):** Depends solely on itself, the Go standard library (plus `eventsalsa.dev/spectest` in `*_test.go`), and an optional minimal Shared Kernel. Keep any Shared Kernel tiny (immutable value primitives only) and never use it to leak domain state or weaken bounded-context containment. Define business refusals as exported sentinel errors distinguishable from infrastructure faults, classified centrally on the command bus.
- **Outer adapters (`<context>/infra`) and delivery edges:** `<context>/infra` adapters depend inward on their own context's `<context>/domain` and `<context>/public`, plus external `*/public` contracts via Anti-Corruption Layers (ACL)—never on another context's Domain or Infra. Isolate third-party external gateway clients (Outbound ACLs translating domain inputs to HTTP/gRPC/SDK calls) inside `<context>/infra`, injecting transport dependencies from `bootstrap` without exposing external SDKs to `<context>/domain`. Delivery entrypoints (HTTP, gRPC, CLI, including third-party inbound webhooks after signature verification) depend solely on `*/public` contracts and wired buses rather than `<context>/domain` or `<context>/infra`.
- **Published contracts:** Cross-context integration flows exclusively through immutable, versioned **Published Contracts** translated at Outbound and Inbound ACLs.
- **Composition root (`bootstrap`):** Instantiates and wires domain and adapter components into runnable CQRS buses and background daemons without containing business rules or owning external transport servers and routes. External delivery packages mount servers and CLI handlers over those wired buses.
- **Test tracing isolation:** Keep choreography tracing (`eventsalsa.dev/choreo`) strictly in test packages (`*_test.go`).

## 2. Tactical CQRS & Transactional Consistency

- **Write/read separation:** Mutate state exclusively via `command.Bus` (`error`) and serve presentation, API, and reporting reads via `query.Bus` (`query.Execute[R]`), mounting `query.DisallowInCommandMiddleware()` to enforce command-scope read isolation at runtime. Write paths must not invoke `query.Bus` or rely on async/presentation read models for invariants. Prefer single-aggregate invariants or async policies/compensations; for genuine set-based or cross-aggregate constraints (e.g., uniqueness, hard quotas), enforce them inside the write transaction via DB constraints, reservation tables, or same-transaction inline lookup tables. Match exact concrete types (`T` vs `*T`) across buses.
- **Single-command, single-aggregate atomicity:** Dispatch at most one command intent per delivery or inbound ACL request, committing **at most one aggregate** mutation per database transaction (alongside optional same-transaction inline projections). Coordinate multi-aggregate workflows asynchronously through committed events triggering pure domain policies that issue independent follow-up commands.
- **Edge auth & bus pipelines:** Authenticate callers and enforce authorization at the delivery edge before `command.Bus`. Order command middlewares outermost-first: `command.ObservabilityMiddleware -> command.DisallowNestedCommandMiddleware -> [optional inner / test trace middleware] -> command.ErrorClassifierMiddleware -> command.RetryMiddleware`, keeping rejections distinguishable via `command.IsRejected(err)`, and mount `query.ObservabilityMiddleware -> query.DisallowInCommandMiddleware` on `query.Bus`. Pass transactions explicitly; never store them in `context.Context`. Delivery and external ingress edges act as trust boundaries: keep internal errors explicit for domain logic and observability, map untrusted edge failures to uniform, non-disclosing external responses, and keep transport acknowledgements decoupled from domain outcomes.
- **Immutable versioned contracts:** Explicitly version all public commands, queries, integration contracts, and persisted domain event schemas (`v1`, `v2`, ...), introducing new versions side-by-side rather than mutating released schemas in place.

## 3. Tactical Definition vs. Implementation Interpretation

- Keep tactical modeling (aggregates, commands, events, policies, read models, contracts, ACLs, external systems) decoupled from persistence, transport, and messaging mechanics; baseline skills and enabled add-ons define how they map to Go.

## 4. Baseline Verification Gates

1. `gofmt -l .` returns empty output and `go vet ./...` passes.
2. `go test -race -count=1 ./...` passes.
3. `go-arch-lint check` passes when `.go-arch-lint.yml` is configured.
4. Configured local lint and security checks (such as `golangci-lint`, `gosec`, and `govulncheck` when configured or installed) pass.
5. `eventsalsa check-events -dir . [-against main]` passes when domain events exist, and `eventsalsa check-specs -dir . [-level strict|loose]` passes when a `specs/` bundle exists.
6. When `specs/` contains `.choreo` specs: `choreo lint -strict`, live trace capture (`CHOREO_TRACE_OUT`), `choreo verify`, and `choreo diff -base ./specs -head <trace>` pass with `+0 / -0 / ~0`. Choreography trace spans must originate from wrapping real production adapters, never manually synthesized in tests.
7. Anchor deterministic Go codegen in committed, idempotent `//go:generate` directives using module-pinned `go run` / `go tool` invocations (`go generate ./...` stays clean); run one-off/timestamped migration generators manually.
8. Spec-driven work under `eventsalsa-spec-workflow` is not complete until Gate 2 verification (including live `CHOREO_TRACE_OUT`, `choreo verify`, and `choreo diff`) and Gate 3 isolated clean-room Oracle verification (`eventsalsa-oracle` Session A and Session B) both return `PASS`.
