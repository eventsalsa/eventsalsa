---
name: eventsalsa-choreo-trace
description: Test-only eventsalsa.dev/choreo/trace instrumentation for Event-Sourced and State-Based flows, projections (WrapInlineProjection and RecordProjectionUpdate), reactors, relays, ACLs, external calls, and CHOREO_TRACE_OUT export.
---

# Choreography Trace Instrumentation (`eventsalsa-choreo-trace`)

Attaches `eventsalsa.dev/choreo/trace` strictly inside test packages (`*_test.go` and `integration_test/`) so live integration runs export `CHOREO_TRACE_OUT` traces verified against `.choreo` specs via `choreo verify`. Keep production packages free of `eventsalsa.dev/choreo` imports and test bypass flags. Note that `eventsalsa.dev/choreo/trace` is a standalone Go module rather than a package inside `eventsalsa.dev/choreo` (fetch it separately via `go get eventsalsa.dev/choreo/trace`).

## 1. Scenario Tagging & Trace Export

- Map every `.choreo` `scenario "<slug>"` 1:1 to an integration flow tagged with `choreo.WithFlowKey(ctx, "<slug>")` (or equivalent `choreo.WithTraceState` test middleware).
- When `CHOREO_TRACE_OUT` or `CHOREO_RAW_DIR` is set, export traces via `rec.WriteSnapshotOrRaw(os.Getenv("CHOREO_TRACE_OUT"))` and verify with `choreo verify -spec ./specs -trace <trace.json>`.
- Keep replay, migration, authentication-failure (`401`/`403`), and stress probes untraced when exporting `CHOREO_TRACE_OUT`.

## 2. Attachment Points (`*_test.go` Only)

- **Commands & Actors:** Attach `trace.CommandMiddleware(rec, "<bc>", ...)` or `trace.RoutedCommandMiddleware` inside the command bus inner middleware slot with `trace.WithActorExtractor(...)`. Entry commands vs. policy-dispatched commands derive strictly from causal topology (no domain ancestor—`parentID == ""` or parent is `KindBoundary{BoundaryInboundACL}` / `KindExternal`—vs. underneath an event or policy); do not mark commands manually.
- **Events:**
  - **Event-Sourced (`cqrspostgres`):** Wrap the store with `trace.WrapEventStore(rec, "<bc>", rawStore)` while passing the **raw** `*storepostgres.Store` to `consumer.New` (requires `store.EventReader` + `dispatcher.HeadQuerier`).
  - **State-Based:** Record emitted domain events around state writes via `trace.RecordEventEmission` (optional `trace.WithEventStepID`) or `trace.RunEventEmission`. When deferring spans until `pgx.BeginFunc` commits while carrying event `TraceState` into outbox metadata, use `trace.NewTxBuffer(rec, "<bc>")` (`Commit` / `Discard`) strictly inside `integration_test/` by wrapping existing `bootstrap`-injected `persistence.Adapter` / outbox ports—never pass `TxBuffer` into `internal/` or add test-only commit hooks or `TxRunner` interfaces to production code. When wrapping an `OutboxWriter` with `TxBuffer`, handle internal events that are not published to the outbox explicitly so trace spans are not silently dropped by a catch-all `default: return nil`.
- **Projections:**
  - Wire trace adapters strictly around real production handlers and projections—avoid synthesizing trace-only dummy projections to satisfy a spec graph (if a spec declares a projection update, the production path should actually execute it, or the spec should omit it).
  - **Event-Sourced inline (`cqrspostgres`):** Wrap `cqrspostgres.Projection` / `BatchProjection` with `trace.WrapInlineProjection` (or `trace.WrapInlineBatchProjection`). `readModel` is recorded verbatim, so pass `<bc>.<projection_name>` explicitly to match the spec compiler default.
  - **State-Based inline:** Call `trace.RecordProjectionUpdate(ctx, rec, "<bc>", trace.ProjectionStep{Name: "<projection>", ReadModel: "<bc>.<projection_name>", Operation: "upsert", Delivery: "inline"})` (or `buf.RecordProjectionUpdate` when using `trace.NewTxBuffer` to defer until commit) so `KindProjection` nodes attach beneath the current causal step.
  - **Async consumers:** Wrap with `trace.WrapTxProjection` or `trace.WrapDetachedProjection`.
- **Direct `policy` reactors & outbox-backed `TxReactor` policies:** Wrap with `trace.WrapReactor(rec, "<bc>", r, trace.WithPolicyName("<PolicyName>"))` or `trace.WrapTxReactor(rec, "<bc>", r, trace.WithPolicyName("<PolicyName>"))`. When a `Reactor` or `TxReactor` publishes follow-up command messages to an outbox or broker instead of calling `command.Bus.Dispatch` in-process, rehydrate downstream subscriber contexts via `trace.ForMessageMetadata(ctx, rec, msg.Metadata, trace.WithPolicy("<bc>", "<PolicyName>"))` so follow-up commands attach beneath the policy step rather than the originating event.
- **Outbound external calls (`policy ... { calls <External> via "<Outbound ACL>" }`):** Wire the real `<ctx>/infra/gateways/` adapter against a protocol stub (for example, `httptest.Server`) and instrument outbound crossings via `trace.RunExternalCall(ctx, rec, "<bc>", "<External>", fn, trace.WithOutboundACL("<Outbound ACL>"))`. For outbound HTTP gateways that accept an injected `*http.Client` or transport, optionally use `trace.WrapHTTPClient` / `trace.WrapHTTPTransport`, which record transport errors and HTTP status `>= 400` as rejected while preserving the response and error.
- **Inbound external signals (`external <External> { dispatches <Cmd> via "<Inbound ACL>" }`):** Wrap the real ingress adapter at the test seam with `trace.RunInboundExternal(ctx, rec, "<bc>", "<External>", fn, trace.WithInboundACL("<Inbound ACL>"))`. Commands dispatched inside `fn` inherit `Step.External = "<External>"` automatically from the enclosing `BoundaryInboundACL` step. Keep unauthenticated or malformed edge failures outside `RunInboundExternal`, or stop at the boundary with no child command.
- **Broker relays & ACLs:** Wrap outbound relay reactors with `trace.WrapReactor(rec, "<bc>", relay, trace.WithReactorAsRelay())`. Add thin test publisher and router wrappers using `choreo.TraceStateFromContext`, `rec.BoundedContext(...).RecordStepCtx`/`RunInStep`, and message headers to emit `BoundaryOutboundACL`, `BoundaryIntegrationEvent`, `BoundaryInboundACL`, and `KindPolicy`.
