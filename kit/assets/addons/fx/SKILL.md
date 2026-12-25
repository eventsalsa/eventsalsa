---
name: eventsalsa-fx
addon: fx
summary: Uber fx DI module boundaries, extensible middleware groups, and fx.Decorate testability
description: Compose Eventsalsa composition root modules with Uber fx while keeping delivery endpoints separate and runtime bindings overridable in integration tests.
---

# Uber `fx` Dependency Injection (`go.uber.org/fx`)

Applies when composing Eventsalsa modules, CQRS buses, and background daemons with Uber `fx`.

1. **Clean composition root:** Keep `fx` modules (`bootstrap/fx/`) focused on instantiating and wiring domain and adapter components into `*command.Bus`, `*query.Bus`, and lifecycle-managed daemons/routers; mount external delivery packages (HTTP, gRPC, CLI) over those exported buses in `cmd/`.
2. **Avoid rigid `fx.Private` locks on wrappable bindings:** Keep runtime bindings that integration tests decorate (`store.EventStore`, inline/async projections, `consumer.Reactor`s, Watermill publishers, outbound gateway port interfaces, ingress adapter seams, or command middleware) overridable from parent scopes rather than sealing them behind un-decoratable `fx.Private` boundaries.
3. **Extensible inner command middleware groups:** Collect optional inner command middlewares via an `fx` value group (`group:"..."` with `fx.ParamTags` / `fx.ResultTags`) and slot them cleanly between `command.DisallowNestedCommandMiddleware` and `command.RetryMiddleware` so tests inject tracing or test hooks without duplicating bus constructors.
4. **Concrete store + `store.EventStore` (`fx.Annotate` + `fx.Decorate`):** Provide concrete `*storepostgres.Store` (`consumer.New` needs `store.EventReader` + `dispatcher.HeadQuerier` on the concrete store) alongside interface `store.EventStore` (`fx.Annotate(..., fx.As(new(store.EventStore)))`), plus wrappable inline/async projections, `consumer.Reactor`s, outbound gateway port interfaces, and ingress adapter seams so integration tests apply `fx.Decorate` (`trace.WrapEventStore`, `trace.WrapInlineProjection`, `trace.WrapReactor`, `trace.RunExternalCall`, `trace.RunInboundExternal`) strictly inside `*_test.go`.
