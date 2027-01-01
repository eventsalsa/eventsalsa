---
name: eventsalsa-fx
summary: Uber fx DI composition root boundaries with coordinated worker supervision and decoratable runtime bindings
description: Compose eventsalsa bootstrap modules with Uber fx while keeping DI wiring free of per-BC goroutine orchestration, supervising workers centrally, and keeping runtime seams overridable in integration tests.
---

# Uber `fx` Composition Root (`eventsalsa-fx`)

Dependency-injection interpretation for `bootstrap/` when using `go.uber.org/fx`.

1. **Pure wiring in `bootstrap/fx/`:** Keep per-BC `fx` modules scoped to instantiating and wiring domain/infra adapters, CQRS buses, and runnable components; mount external delivery servers over those exported buses in `cmd/`. Reserve per-module `fx.Lifecycle` hooks for passive resource teardown (such as closing pools or shared connections)—do not hand-roll per-BC goroutine loops, readiness harnesses, or shutdown orchestration inside DI wiring.
2. **Centralized worker supervision:** Collect long-lived workers (daemons, routers, forwarders) into one coordinated runtime supervisor (for example via an `fx` value group) rather than independent per-BC `OnStart`/`OnStop` loops. Drive the supervised worker group from `cmd/` (recommended) or wire a single shared supervisor to `fx.Shutdowner` (with `fx.ExitCode`) so any post-startup failure cancels siblings, drains cleanly before passive resources close, and exits non-zero (per `eventsalsa-messaging` §4).
3. **Keep test-wrapped seams decoratable:** Do not seal runtime seams that integration tests wrap (`store.EventStore`, projections, reactors, publishers, outbound gateway ports, ingress seams, or inner command middleware) behind un-decoratable `fx.Private` scopes.
4. **Extensible middleware group:** Collect optional inner command middlewares via an `fx` value group slotted between `DisallowNestedCommandMiddleware` and `ErrorClassifierMiddleware` / `RetryMiddleware` so tests inject tracing hooks without duplicating bus constructors.
5. **Expose concrete store alongside interface:** Provide both concrete `*storepostgres.Store` (required by `consumer.New`) and the `store.EventStore` interface via annotation so test-only `fx.Decorate` wraps `store.EventStore` cleanly without hiding the raw store.
