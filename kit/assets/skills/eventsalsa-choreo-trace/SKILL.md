---
name: eventsalsa-choreo-trace
description: Test-only eventsalsa.dev/choreo/trace instrumentation for Event-Sourced and State-Based flows, projections (WrapInlineProjection and RecordProjectionUpdate), reactors, relays, ACLs, external calls, and CHOREO_TRACE_OUT export.
---

# Choreography Trace Instrumentation (`eventsalsa-choreo-trace`)

Attaches `eventsalsa.dev/choreo/trace` strictly inside test packages (`*_test.go` and `integration_test/`) so live integration runs export `CHOREO_TRACE_OUT` traces verified against `.choreo` specs via `choreo verify`. Keep production packages free of `eventsalsa.dev/choreo` imports and test bypass flags.

## 1. Scenario Tagging & Trace Export

- Map every `.choreo` `scenario "<slug>"` 1:1 to an integration flow tagged with `choreo.WithFlowKey(ctx, "<slug>")` (or equivalent `choreo.WithTraceState` test middleware).
- When `CHOREO_TRACE_OUT` or `CHOREO_RAW_DIR` is set, export traces via `rec.WriteSnapshotOrRaw(os.Getenv("CHOREO_TRACE_OUT"))` and verify with `choreo verify -spec ./specs -trace <trace.json>`.
- Keep replay, migration, authentication-failure (`401`/`403`), and stress probes untraced when exporting `CHOREO_TRACE_OUT`.

## 2. Attachment Points (`*_test.go` Only)

- **Commands & Actors:** Attach `trace.CommandMiddleware(rec, "<bc>", ...)` or `trace.RoutedCommandMiddleware` inside the command bus inner middleware slot with `trace.WithActorExtractor(...)` (and optional `trace.WithExternalExtractor(...)` for dynamic partner identities).
- **Events:**
  - **Event-Sourced (`cqrspostgres`):** Wrap the store with `trace.WrapEventStore(rec, "<bc>", rawStore)` while passing the **raw** `*storepostgres.Store` to `consumer.New` (requires `EventReader` + `HeadReader`).
  - **State-Based:** Record emitted domain events around state writes via `trace.RecordEventEmission` or `trace.RunEventEmission`.
- **Projections:**
  - **Event-Sourced inline (`cqrspostgres`):** Wrap `cqrspostgres.Projection` / `BatchProjection` with `trace.WrapInlineProjection`.
  - **State-Based inline:** Call `trace.RecordProjectionUpdate(ctx, rec, "<bc>", trace.ProjectionStep{Name: "<projection>", ReadModel: "<read_model>", Operation: "upsert", Delivery: "inline"})` so `KindProjection` nodes attach beneath the current causal step.
  - **Async consumers:** Wrap with `trace.WrapTxProjection` or `trace.WrapDetachedProjection`.
- **Direct `policy` reactors:** Wrap with `trace.WrapReactor(rec, "<bc>", r, trace.WithPolicyName("<PolicyName>"))`.
- **Outbound external calls (`policy ... { calls <External> via "<Outbound ACL>" }`):** Wire the real `<ctx>/infra/gateways/` adapter against a protocol stub (e.g., `httptest.Server`) and instrument outbound traffic via `trace.WrapHTTPClient`, `trace.WrapHTTPTransport`, or `trace.RunExternalCall` (`trace.WithOutboundACL`).
- **Inbound webhooks (`command <Cmd> public from <External> via "<Inbound ACL>"`):** Wrap the real signed webhook delivery handler with `trace.ExternalWebhookMiddleware` (`trace.WithInboundACL`, `trace.WithWebhookMatcher`, `trace.WithWebhookResolver`) or `trace.RunExternalWebhook` (`trace.WithInboundACL`).
- **Broker relays & ACLs:** Wrap outbound relay reactors with `trace.WrapReactor(rec, "<bc>", relay, trace.WithReactorAsRelay())`. Add thin test publisher and router wrappers using `choreo.TraceStateFromContext`, `rec.BoundedContext(...).RecordStepCtx`/`RunInStep`, and message headers to emit `BoundaryOutboundACL`, `BoundaryIntegrationEvent`, `BoundaryInboundACL`, and `KindPolicy`.
