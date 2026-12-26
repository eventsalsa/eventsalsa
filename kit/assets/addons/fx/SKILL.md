---
name: eventsalsa-fx
addon: fx
summary: Uber fx DI composition root boundaries with decoratable runtime bindings
description: Compose eventsalsa bootstrap modules with Uber fx while keeping delivery separate and runtime seams overridable in integration tests.
---

# Uber `fx` Composition Root (`fx`)

Dependency-injection interpretation for `bootstrap/` when using `go.uber.org/fx`.

1. **Composition only:** Keep `fx` modules scoped to instantiating and wiring domain/infra adapters, CQRS buses, and lifecycle-managed daemons/routers. Mount external delivery servers over those exported buses in `cmd/`.
2. **Keep test-wrapped seams decoratable:** Do not seal runtime seams that integration tests wrap (`store.EventStore`, projections, reactors, publishers, outbound gateway ports, ingress seams, or inner command middleware) behind un-decoratable `fx.Private` scopes.
3. **Extensible middleware group:** Collect optional inner command middlewares via an `fx` value group slotted between `DisallowNestedCommandMiddleware` and `RetryMiddleware` so tests inject tracing hooks without duplicating bus constructors.
4. **Expose concrete store alongside interface:** Provide both concrete `*storepostgres.Store` (required by `consumer.New`) and the `store.EventStore` interface via annotation so test-only `fx.Decorate` wraps `store.EventStore` cleanly without hiding the raw store.
