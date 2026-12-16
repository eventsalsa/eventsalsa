---
name: eventsalsa-choreo
addon: choreo
summary: 4-step .choreo tactical specification, integration trace conformance oracle, and Go choreo/trace mapping
description: Drive architecture and integration conformance with tactical .choreo specifications, test-only choreo/trace wrappers, choreo verify, and choreography diffs.
---

# Choreography Specifications & Trace Verification (`eventsalsa/choreo`)

## Tactical Specification (`.choreo`)

1. **4-step AI Factory loop:**
   - **Specify:** Author behavioral specs (`choreo fmt -w`, `choreo lint -strict`) modeling actors, contexts, aggregates, commands, events, policies, read models, published contracts, and scenarios.
   - **Build:** Implement isolated `domain/` models and deterministic unit suites.
   - **Integrate & Check:** Wire adapters and verify architectural boundaries (`go-arch-lint check`) plus schema evolution and spec parity (`forge check-events` `EVENT005`).
   - **Verify & Diff:** Run integration tests exporting `CHOREO_TRACE_OUT` -> validate traces with `choreo verify -spec <specs> -trace <trace.json>`, and run `choreo render`, `choreo diff`, and `choreo check` as external CLI/CI steps over exported traces.
2. **Contract vs. implementation boundary:** `.choreo` is a tactical behavioral contract and trace conformance oracle—not code generation. Express business branching via distinct domain events, command `rejects`, and scenarios, while keeping runtime predicates, deep nested value-object structs, HTTP/gRPC route shapes, SQL tables/codecs, and repository transactions in Go, Protobuf, and SQL.
3. **Multi-file organization & grammar hygiene:** Keep shared `actor` declarations in `specs/actors.choreo`, place each bounded context under `specs/<context>/`, scope context flows in `specs/<context>/scenarios/`, and place multi-context sagas in `specs/journeys/`. Keep read-only `projection <Name> { delivery inline|async; on ... }` separate from `policy <Name> { on <Event> { dispatches ... } }`, outbound context contracts `on <Event> { publishes <contract> via "<Outbound ACL>" }`, and inbound contract rules `policy <Name> { on contract <contract> via "<Inbound ACL>" { dispatches ... } }` (`CHOREO004`/`CHOREO104`). Bind `public by <Actor>` only to genuine external human or partner system actors, and model automated internal steps via `policy`.

```text
actor Guest

context bookings {
  aggregate Booking { snapshot every 3 }
  projection booking_summaries { delivery inline; on BookingRequested, BookingVerified }
  contract bookings.integration.booking_requested.v1

  event BookingRequested v1 frozen {
    aggregate Booking
    fields { booking_id: uuid; guest_id: uuid; nights: int64; promo_code: string? }
  }
  event BookingVerified v1 { aggregate Booking }

  command RequestBooking public by Guest {
    aggregate Booking
    rejects "invalid dates"
    emits BookingRequested
  }
  command VerifyBooking { aggregate Booking; emits BookingVerified }

  on BookingRequested { publishes bookings.integration.booking_requested.v1 via "BookingRequested Outbound ACL" }
  policy VerificationPolicy { on BookingRequested { dispatches VerifyBooking } }
}

scenario "happy-booking" {
  flow bookings.RequestBooking by Guest -> succeeded {
    reaches bookings.BookingRequested, bookings.BookingVerified
    publishes bookings.integration.booking_requested.v1
  }
}
```

## Implementation Interpretation (Go + `choreo/trace`)

Attach `eventsalsa.dev/choreo` and `eventsalsa.dev/choreo/trace` exclusively inside integration test helpers (`*_test.go`):

- **Scenarios & export:** Wrap scenario entry contexts with `choreo.WithFlowKey(ctx, "<scenario>")` and write traces on test teardown via `rec.WriteSnapshotOrRaw(os.Getenv("CHOREO_TRACE_OUT"))` (keep migration, replay, and key-erasure stress tests untraced when exporting `CHOREO_TRACE_OUT` for `choreo verify`).
- **Public commands & actors** → `trace.CommandMiddleware` with `trace.WithActorExtractor`.
- **Domain events** → `trace.WrapEventStore(rec, "<bc>", rawStore)` for `cqrspostgres`, passing the raw `*storepostgres.Store` to `consumer.New` (requires `EventReader` + `HeadReader`).
- **Read models** → `trace.WrapInlineProjection`, `trace.WrapTxProjection`, or `trace.WrapDetachedProjection`.
- **Direct intra-context `policy`** → `trace.WrapReactor(rec, "<bc>", r, trace.WithPolicyName("<PolicyName>"))`.
- **Broker relays, ACLs & integration contracts** → wrap outbound relay reactors with `trace.WrapReactor(rec, "<bc>", relay, trace.WithReactorAsRelay())`. Because `choreo/trace` includes no broker-specific middleware, implement thin test-only publisher and router wrappers using `choreo.TraceStateFromContext`, `rec.BoundedContext(...).RecordStepCtx`/`RunInStep`, and message headers to emit `BoundaryOutboundACL`, `BoundaryIntegrationEvent`, `BoundaryInboundACL`, and `KindPolicy`.
