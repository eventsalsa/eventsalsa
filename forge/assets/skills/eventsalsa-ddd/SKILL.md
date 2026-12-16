---
name: eventsalsa-ddd
description: Opinionated interpretation of Tactical Design (.choreo specs and domain briefs) into Go domains (Decider, policies, spectest), CQRS buses, Event-Sourced or State-Based persistence, and choreo/trace verification.
---

# Tactical DDD, CQRS & Choreography Implementation (`eventsalsa-ddd`)

One opinionated end-to-end interpretation bridging **Tactical Design** (`.choreo` specifications and domain briefs) and **Go Runtime Implementation**.

## 1. The 4-Step AI Factory Loop & Traceability

1. **Specify:** Author behavioral specs in `.choreo` (`choreo fmt -w`, `choreo lint -strict`) alongside a Domain Brief whose business rules and conditionals are explicitly numbered. Keep shared `actor` declarations in `specs/actors.choreo`, bounded contexts under `specs/<context>/`, context flows under `specs/<context>/scenarios/`, and multi-context sagas under `specs/journeys/`.
2. **Build (`Brief -> spectest` 1:1 traceability):** Implement isolated `<ctx>/domain` models and verify **every** numbered business rule, threshold, and refusal from the Domain Brief with explicit `spectest` cases in deterministic unit suites.
3. **Integrate & Check:** Wire `<ctx>/infra`, composition roots (`bootstrap`), and delivery edges (`http/`, `grpc/`, CLI), passing `go-arch-lint check` and `forge check-events` (`EVENT001`–`EVENT005`).
4. **Verify & Diff (`.choreo scenario -> WithFlowKey` 1:1 traceability):** Map every `.choreo` `scenario` 1:1 to an integration flow tagged via `choreo.WithFlowKey(ctx, "<scenario>")` (or `choreo.WithTraceState(ctx, choreo.TraceState{FlowKey: "<scenario>", ...})` inside test-only HTTP middleware). Resolve relative `CHOREO_TRACE_OUT` paths against the repository root (note `go test ./integration_test` executes with working directory `integration_test/`), export live traces when `CHOREO_TRACE_OUT` or `CHOREO_RAW_DIR` is set via `rec.WriteSnapshotOrRaw(os.Getenv("CHOREO_TRACE_OUT"))`, keep declared commands exercised across `.choreo` scenarios so `choreo verify -spec <specs> -trace <trace.json>` passes without suppressing unexercised declarations, and run `choreo render`, `choreo diff`, and `choreo check` as CLI/CI steps.

## 2. Tactical Specification Model (`.choreo`)

- **Behavioral oracle, not code generation:** Keep runtime predicates, nested value-object structs, HTTP/gRPC route shapes, SQL codecs, and transaction boundaries in Go, Protobuf, and SQL; express branching in `.choreo` via distinct domain events, command `rejects`, and scenarios.
- **Grammar hygiene (`CHOREO004` / `CHOREO104`):** Keep read-only `projection <Name> { delivery inline|async; on ... }` distinct from side-effecting `policy <Name> { on <Event> { dispatches ... } }`, outbound context contracts `on <Event> { publishes <contract> via "<Outbound ACL>" }`, and inbound contract rules `policy <Name> { on contract <contract> via "<Inbound ACL>" { dispatches ... } }`. Bind `public by <Actor>` strictly to external human or partner system roles (splitting commands when actor intentions diverge), and model internal automation with `policy`.

```text
actor Guest

context booking {
  aggregate Booking { snapshot every 3 }
  projection booking_summaries { delivery inline; on BookingRequested, BookingVerified }
  contract booking.integration.booking_requested.v1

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

  on BookingRequested { publishes booking.integration.booking_requested.v1 via "BookingRequested Outbound ACL" }
  policy VerificationPolicy { on BookingRequested { dispatches VerifyBooking } }
}

scenario "happy-booking" {
  flow booking.RequestBooking by Guest -> succeeded {
    reaches booking.BookingRequested, booking.BookingVerified
    publishes booking.integration.booking_requested.v1
  }
}
```

## 3. Domain & CQRS Go Interpretation

1. **Functional `Decider[S, E]` (`eventsalsa.dev/cqrs/persistence`):**
   - Implement pure `Initial(id string) S`, `Evolve(state S, event E) S`, and `Decide(state S, cmd C) ([]E, error)`, returning `nil, nil` on idempotent no-ops so persistence skips empty writes.
   - Verify transitions and exported sentinel `errors.New(...)` rejections deterministically with `spectest.For(t, initial, evolve)`, passing IDs and timestamps via commands.
   - Model reactive business rules—both intra-context event reactions and cross-context notice reactions—as pure domain policy functions returning follow-up commands while keeping broker decoding and bus dispatch inside `<ctx>/infra`.
2. **Backend Persistence Interpretation:**
   - **Event-Sourced (`FromEventRepository` or `cqrspostgres.NewSnapshotAdapter` + `eventsalsa.dev/store`, standard AI Factory path):** Persist `[]E` into append-only streams using directory-versioned packages (`events/v1`, `v2`, ...) reusing canonical struct names, guarded by `forge check-events`.
   - **State-Based (`FromStateRepository` + `StateRepository[S]`, or `persistence.NewAdapter` with SQL outbox):** Load current row state, fold `Evolve`, and persist with optimistic row versioning (`WHERE version = $N`); when publishing integration contracts via a transactional SQL outbox (`watermill-sql`), define emitted events under `domain/events/` (or `domain/events.go`) and use `persistence.NewAdapter` inside one `pgx.Tx` so state writes and outbox inserts commit atomically.
3. **CQRS Bus Pipeline & Published Contracts:**
   - Route state mutations via `command.Bus` (`error`) and thin presentation reads via `query.Bus` (`query.Execute[R]`), executing at most one command intent per delivery or inbound ACL request (mutating at most one aggregate per transaction).
   - Register and dispatch matching dynamic types (`T` vs `*T`). Wrap domain sentinels, pre-decide empty-ID refusals (`persistence.ErrEmptyTargetID`), and exhausted optimistic-concurrency conflicts (`persistence.ErrConcurrencyConflict` / `store.ErrOptimisticConcurrency`) with `command.Reject(err)` inside `command.WithErrorClassifier` (`400`/`422`/`409` on HTTP edges—never unmapped `500`), while retrying transient concurrency conflicts (`cqrspostgres.IsConcurrencyConflict(err)`) inside bounded `command.RetryMiddleware`. Mount middlewares outermost-first (`command.ObservabilityMiddleware` -> optional inner/tracing middlewares -> `command.RetryMiddleware` -> optional transaction middleware), keeping rejections distinguishable via `command.IsRejected(err)` unless explicitly wrapped behind `WithMaskRejections` / `WithStrictOpaqueDispatch`.
   - Version public contracts (`public/commands`, `public/queries`, `public/events`, topic constants `*.v1` -> `*.v2`, routes) side-by-side without mutating released schemas.

## 4. Reactive Topology & Trace Wiring (`choreo/trace`)

1. **Intra-context policies:** Under Event Sourcing, default to a `consumer.Reactor` (`eventsalsa.dev/consumer`) in `<ctx>/infra` calling the pure domain policy, restoring causation via `cqrspostgres.ContextWithEventCausation` (`eventsalsa.dev/cqrs/persistence/postgres`), and dispatching via `command.Bus`. Route through a broker topic instead only when explicitly using broker partitioning/worker isolation (or on the State-Based SQL outbox path).
2. **Cross-context contracts & causation:** Forward `event_id` and `trace_id` on outbound message metadata (via `consumer.Reactor` relay in Event Sourcing or transactional SQL outbox without Event Sourcing). In receiving `<ctx>/infra` subscribers (Inbound ACLs), translate wire contracts into local domain notices, call the pure domain policy, and restore `TraceID` and `CausationID = event_id` with an empty `CommandID` (`cqrs.WithObservability`) before calling `command.Bus.Dispatch`.
3. **Test-only `choreo/trace` attachment (`*_test.go`):**
   - **Commands & Actors:** `trace.CommandMiddleware` with `trace.WithActorExtractor`.
   - **Events:** `trace.WrapEventStore(rec, "<bc>", rawStore)` for `cqrspostgres` while passing the raw `*storepostgres.Store` to `consumer.New` (requires `EventReader` + `HeadReader`), or `trace.RecordEventEmission` / `trace.RunEventEmission` around State-Based writes.
   - **Projections:** `trace.WrapInlineProjection`, `trace.WrapTxProjection`, or `trace.WrapDetachedProjection`.
   - **Direct `policy` reactors:** `trace.WrapReactor(rec, "<bc>", r, trace.WithPolicyName("<PolicyName>"))`.
   - **Broker relays & ACLs:** Wrap outbound relay reactors with `trace.WrapReactor(rec, "<bc>", relay, trace.WithReactorAsRelay())`; implement thin test publisher and router wrappers using `choreo.TraceStateFromContext`, `rec.BoundedContext(...).RecordStepCtx`/`RunInStep`, and message headers to emit `BoundaryOutboundACL`, `BoundaryIntegrationEvent`, `BoundaryInboundACL`, and `KindPolicy`. Keep replay, migration, and key-erasure stress tests untraced when exporting `CHOREO_TRACE_OUT`.
