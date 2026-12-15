---
name: eventsalsa-fx
addon: fx
summary: Uber fx DI module boundaries, extensible middleware groups, and fx.Decorate testability
description: Compose Eventsalsa services with Uber fx cleanly without locking out test-time choreo/trace decorators or leaking net/http into bootstrap.
---

# Uber `fx` Dependency Injection (`go.uber.org/fx`)

Applies when composing Eventsalsa modules, CQRS buses, and background daemons with Uber `fx`.

1. **Keep DI modules transport-free:** Keep `fx` wiring (`bootstrap/fx/` or `fx.Module`s) free of `net/http` and delivery transports (`http/`, `grpc/`). Expose `*command.Bus`, `*query.Bus`, and lifecycle-managed daemons/routers, and assemble HTTP/gRPC servers separately in `cmd/`.
2. **Avoid rigid `fx.Private` locks on wrappable bindings:** Keep runtime bindings that integration tests decorate (`store.EventStore`, inline/async projections, `consumer.Reactor`s, Watermill publishers, or command middleware) overridable from parent scopes rather than sealing them behind un-decoratable `fx.Private` boundaries.
3. **Extensible inner command middleware groups:** Collect optional inner command middlewares via an `fx` value group (`group:"..."` with `fx.ParamTags` / `fx.ResultTags`) and slot them cleanly between `command.ObservabilityMiddleware` and `command.RetryMiddleware` so tests inject tracing or test hooks without duplicating bus constructors.
4. **Concrete store + `store.EventStore` (`fx.Annotate` + `fx.Decorate`):** Provide concrete `*storepostgres.Store` (`consumer.New` needs `EventReader` + `HeadReader` on the concrete store) alongside interface `store.EventStore` (`fx.Annotate(..., fx.As(new(store.EventStore)))`), plus wrappable inline/async projections and `consumer.Reactor`s so integration tests apply `fx.Decorate` (`trace.WrapEventStore`, `trace.WrapInlineProjection`, `trace.WrapReactor`) while `eventsalsa.dev/choreo` stays strictly in `*_test.go` and production modules never import `eventsalsa.dev/choreo`.
