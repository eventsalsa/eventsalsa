---
name: eventsalsa-choreo-trace
description: Instrument test-only eventsalsa.dev/choreo/trace decorators around real production adapters and export CHOREO_TRACE_OUT from integration flows.
---

# Choreography Trace Instrumentation (`eventsalsa-choreo-trace`)

Interprets `.choreo` `scenario` contracts into live, test-only verification traces (`eventsalsa.dev/choreo/trace`, standalone Go module) over real production-adapter integration tests (see `eventsalsa-testing` for test tiers, harness layout, and flow naming).

## 1. Strict Production Isolation & Authenticity

- **Test packages only:** Keep all `eventsalsa.dev/choreo` and `choreo/trace` imports strictly inside `*_test.go` / `integration_test/`—zero tracing imports or test bypass flags in production code.
- **Wrap real production adapters only:** Production code owns all gateways, ingress parsing, auth/signature verification, retries, error translation, and ACLs. Test wrappers must strictly observe real production execution—never create dummy trace-only projections, host ACL/gateway logic in `*_test.go`, suppress retries inside instrumentation, or synthesize spans bypassing real adapters. Record every real retry attempt faithfully and compile traces with `choreo.WithPruneSupersededRetries()` when verifying retried failure flows.
- **1:1 scenario tagging & clean traces:** Tag each declared `.choreo` `scenario "<slug>"` with `choreo.WithFlowKey(ctx, "<slug>")`. Keep auth-failure (`401`/`403`), replay, migration, and stress probes untraced when exporting `CHOREO_TRACE_OUT`.
- **Canonical helpers over raw spans:** Use `trace.RunOutboundContract`, `trace.RunInboundContract`, `trace.RunPolicy`, `trace.RunExternalCall`, and `trace.RunInboundExternal` for contract/policy/external boundaries—never fall back to raw `RecordStepCtx` for standard flows.

## 2. Attachment Rules

- **Commands & events:** Slot `trace.CommandMiddleware` / `RoutedCommandMiddleware` inside `ObservabilityMiddleware` and outside `RetryMiddleware`. On Event-Sourced flows, wrap `store.EventStore` with `trace.WrapEventStore` while passing the **raw** `*storepostgres.Store` to `consumer.New`. On State-Based flows, wrap `persistence.Adapter[S, E]` with `trace.WrapStateAdapter` + `WithStateInlineProjections` (or `trace.NewTxBuffer` strictly inside `integration_test/` without modifying production interfaces).
- **Projections & reactors:** Pass explicit `<bc>.<projection_name>` as `readModel` on inline and async projection wrappers. Pass `WithPolicyName("<PolicyName>")` on `WrapReactor`/`WrapTxReactor` (or `WithReactorAsRelay()` for pure outbound relays). Rehydrate outbox/broker-routed follow-up commands with `trace.ForMessageMetadata(..., trace.WithPolicy("<bc>", "<PolicyName>"))`.

## 3. Integration Harness & Reference Example

- Follow `eventsalsa-testing` for test-tier placement, flat `//go:build integration` `TestMain` harness setup, business-purpose naming, and entrypoint prefixes (do not name traced flow files `*_choreo_test.go`).
- **Reference example:** Read [`references/choreo-trace.md`](references/choreo-trace.md) for verified decorator and `CHOREO_TRACE_OUT` export snippets.
