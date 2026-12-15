# Eventsalsa Architectural Rules

Universal architectural and CQRS invariants for `eventsalsa` Go services (with or without Event Sourcing). Pair stack-specific opt-in add-ons via `forge init`.

## 1. Modularity & Clean Architecture

- **Dependency direction over rigid trees:** Organize bounded modules by vertical slice (`domain`, `public`, `infra`) alongside thin delivery edges (`http`/`grpc`) and composition wiring (`bootstrap`)—following your repository's conventions (for example top-level `internal/<module>/{domain,public,infra}`, nested `internal/component/<ctx>` + `internal/delivery/http`, or multi-service monorepo layouts). Split unrelated handlers, events, and policies into focused files by single responsibility.
- **Pure domain:** Keep domain packages free of databases, brokers, transports, and framework serialization (only Go stdlib, local domain subpackages, `eventsalsa.dev/spectest` in `*_test.go`, plus explicit value-object libraries if needed). Model domain rejections as plain sentinel errors classified at the command bus, never via domain methods.
- **Module & layer isolation:** Modules communicate across context boundaries only through published integration contracts translated by inbound adapters. Keep composition roots (`bootstrap`) free of HTTP/gRPC transport packages, keep transport delivery handlers free of `domain` and `infra` internals, keep persistence isolated from sibling projections/reactors/subscribers, and keep `eventsalsa.dev/choreo` tracing strictly inside tests.
- **Versioned public contracts & domain events:** Explicitly version **all public contracts** (commands, queries, integration events/topics, transport routes/APIs) as well as **domain events** (`events/v1`, `v2`, ...). Treat released schemas as immutable—never break existing contracts or persisted wire keys in place; introduce `v(N+1)` cleanly alongside migration/upcasting adapters.
- **`.choreo` specs are non-generative:** When using `.choreo`, treat specs strictly as input design specs and output conformance oracles (`forge check-events` `EVENT005` + live-trace `choreo verify`), never as a compiled/code-generating DSL. Keep runtime predicates, nested value-object structs, HTTP/gRPC route shapes, and storage mechanics in Go (`domain/`, `events/vN`), Protobuf, and SQL.

## 2. CQRS, Edges & Transactional Safety

- **Write/read separation:** Use `command.Bus` (`error` return) for domain state changes and `query.Bus` (`query.Execute[R]`) strictly for thin, side-effect-free **presentation, API, and reporting reads**. Never invoke `query.Bus` inside write workflows, subscribers, or reactors; load authoritative write state inside the command/event boundary. Match exact concrete types (`T` vs `*T`) across buses.
- **One command, one aggregate, atomic tx safety:** Commit every command atomically in one transaction mutating **at most one aggregate** (alongside optional same-tx inline projections); commit projector checkpoints atomically per batch. Edge handlers and inbound ACL subscribers must not perform out-of-band state mutations before dispatching commands; side-effect-free reads stay distinct from state writes.
- **No client or handler multi-command orchestration:** Never circumvent single-aggregate command boundaries by chaining multiple `command.Bus.Dispatch` calls (or sequential write API calls) inside a single HTTP/gRPC/CLI handler, inbound subscriber, or client workflow, or by introducing composite multi-aggregate write endpoints. Partial failure after the first committed command leaves the system permanently inconsistent without rollback—coordinate cross-aggregate workflows asynchronously through persisted domain events -> policies/reactors issuing independent commands.
- **Edge auth & middleware order:** Authenticate callers at the transport edge before `command.Bus` (zero test-only bypass headers in production). Mount command middlewares outermost-first: `command.ObservabilityMiddleware` -> `command.RetryMiddleware` -> optional transaction middleware. Keep `command.Bus` passthrough error behavior by default so callers and DLQs inspect `command.IsRejected(err)`.

## 3. Baseline Verification Gates

1. `gofmt -l .` and `go vet ./...` report zero issues.
2. `go test -race -count=1 ./...` passes.
3. `go-arch-lint check` enforces your Clean Architecture, module contract, and layer rules in `.go-arch-lint.yml` across any repo or monorepo layout.
4. `forge check-events -dir . [-against main] [-discovery auto|eventmap-gen]` passes when domain events exist (use `-discovery eventmap-gen` for strict `eventmap-gen`-only discovery with zero folder guessing).
