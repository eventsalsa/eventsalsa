---
name: eventsalsa-fx
addon: fx
summary: Uber fx DI module boundaries, extensible middleware groups, and fx.Decorate testability
description: Compose Eventsalsa composition root modules with Uber fx while keeping delivery endpoints separate and runtime bindings overridable in integration tests.
---

# Uber `fx` Dependency Injection (`go.uber.org/fx`)

Applies when composing Eventsalsa modules, CQRS buses, and background daemons with Uber `fx`.

1. **Clean composition root & eager daemons:** Keep `fx` modules (`bootstrap/fx/`) focused on instantiating and wiring domain and adapter components into `*command.Bus`, `*query.Bus`, and lifecycle-managed daemons/routers; mount external delivery endpoints (`http/`, `grpc/`, CLI) over those exported buses in `cmd/`. Because Uber `fx` constructs providers lazily only when consumed, add explicit `fx.Invoke(...)` hooks referencing background workers (`*consumer.Daemon`, `*message.Router`) so subscribers and relays actually register and start.
2. **Avoid rigid `fx.Private` & type collisions across contexts:** Keep runtime bindings that integration tests decorate (`store.EventStore`, inline/async projections, `consumer.Reactor`s, Watermill publishers, or command middleware) overridable from parent scopes rather than sealing them behind `fx.Private` boundaries. When multiple bounded contexts provide identical adapter interfaces (such as `cqrspostgres.EventCodec[any]`), distinguish them using named tags (`fx.ResultTags`/`fx.ParamTags`) or lightweight per-context wrapper interfaces so providers never collide.
3. **Extensible inner command middleware groups:** Collect optional inner command middlewares via an `fx` value group (`group:"..."` with `fx.ParamTags` / `fx.ResultTags`) and slot them cleanly between `command.ObservabilityMiddleware` and `command.RetryMiddleware` so tests inject tracing or test hooks without duplicating bus constructors.
4. **Concrete store + `store.EventStore` (`fx.Annotate` + `fx.Decorate`):** Provide concrete `*storepostgres.Store` (`consumer.New` needs `EventReader` + `HeadReader` on the concrete store) alongside interface `store.EventStore` (`fx.Annotate(..., fx.As(new(store.EventStore)))`), plus wrappable inline/async projections and `consumer.Reactor`s so integration tests apply `fx.Decorate` (`trace.WrapEventStore`, `trace.WrapInlineProjection`, `trace.WrapReactor`) strictly inside `*_test.go`.
