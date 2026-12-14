# Eventsalsa Architectural Rules

Universal architectural and CQRS invariants for `eventsalsa` Go services (Go 1.27+ with stdlib `"uuid"`, with or without Event Sourcing). Pair stack-specific opt-in add-ons via `forge init`.

## 1. Modularity & Clean Architecture (`FORGE001`–`FORGE006`)

- **Vertical slices & single responsibility:** Organize multi-module services vertically (`internal/<module>/{domain,public,infra}`) with thin edge transports (`http/`, `grpc/`) and a composition root (`bootstrap/`). Keep files focused by single responsibility (split distinct commands, events, policies, handlers, and resource groups rather than stacking unrelated types into catch-all files).
- **Pure domain (`FORGE001`):** `internal/<mod>/domain` may import only Go stdlib and local `domain/...` (`eventsalsa.dev/spectest` in `*_test.go`)—no DB, broker, transport, or serialization dependencies. Model domain rejections as plain sentinel errors classified at the command bus, never via domain methods.
- **Cross-module & boundary isolation (`FORGE002`–`FORGE006`):** Modules interact across boundaries only via published contracts (`public/events`) translated by inbound adapters. Keep `bootstrap/` free of HTTP packages (`FORGE003`), transports free of `domain/`/`infra/` internals (`FORGE004`), persistence isolated from sibling infra (`FORGE006`), and test/choreography tracing (`choreo`) strictly out of production code (`FORGE005`).
- **Versioned public contracts & domain events:** Explicitly version **all public contracts** (`public/{commands,queries,events}`, transport routes/APIs, and integration topics) as well as **domain events** (`events/v1`, `v2`, ...). Treat released schemas as immutable—never break existing contracts or persisted wire keys in place; introduce `v(N+1)` cleanly alongside migration/upcasting adapters.

## 2. CQRS, Edges & Transactional Safety

- **Write/read separation:** Use `command.Bus` (`error` return) for domain state changes and `query.Bus` (`query.Execute[R]`) strictly for thin, side-effect-free **presentation, API, and reporting reads**. Never invoke `query.Bus` inside write workflows, subscribers, or reactors; load authoritative write state inside the command/event boundary. Match exact concrete types (`T` vs `*T`) across buses.
- **Atomic write boundary (Tx safety):** Commit persistent writes atomically inside command execution (including optional same-tx inline projections) or projector checkpoint transactions. Edge handlers and inbound ACL subscribers must not perform out-of-band state mutations before dispatching commands; side-effect-free reads stay distinct from state writes.
- **Edge auth & middleware order:** Authenticate callers at the transport edge before `command.Bus` (zero test-only bypass headers in production). Mount command middlewares outermost-first: `command.ObservabilityMiddleware` -> `command.RetryMiddleware` -> optional transaction middleware. Keep `command.Bus` passthrough error behavior by default so callers and DLQs inspect `command.IsRejected(err)`.

## 3. Baseline Verification Gates

1. `gofmt -l .` and `go vet ./...` report zero issues.
2. `go test -race -count=1 ./...` passes.
3. `forge check-arch -dir .` reports zero `FORGE001`–`FORGE006` violations (and `forge check-events -dir . [-against main]` passes when domain events exist).
