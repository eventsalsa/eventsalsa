---
name: eventsalsa-ddd
description: Opinionated interpretation of Tactical Design (.choreo specs, domain.md, and optional infra.md) into Go domains (Decider, policies, spectest), CQRS buses, Event-Sourced or State-Based persistence, and choreo/trace verification.
---

# Tactical DDD, CQRS & Choreography Implementation (`eventsalsa-ddd`)

One opinionated end-to-end interpretation bridging **Tactical Design** (`.choreo` specifications and living `domain.md` specs) and **Go Runtime Implementation** (with optional `infra.md` overrides).

## 1. The 4-Step Spec-First Loop & Traceability

1. **Specify (`specs/` bundle):** Author behavioral contracts in `.choreo` (`choreo fmt -w`, `choreo lint -strict`) paired with living `domain.md` specs and strictly optional `infra.md` overrides:
   - **Behavioral `.choreo`:** Shared `actor` and `external` declarations in `specs/actors.choreo`, bounded contexts in `specs/<context>/<context>.choreo`, flows under `specs/<context>/scenarios/`, and multi-context sagas under `specs/journeys/`.
   - **Domain spec (`domain.md`):** Present-tense behavioral source of truth (`specs/domain.md` for shared terms, service map, and cross-context compliance/retention rules; `specs/<context>/domain.md` per bounded context; optional `specs/journeys/<journey>.md` solely for cross-context SLA or compensation notes). Use **plain Markdown numbered lists (`1.`, `2.`, `3.`)** for business rules, thresholds, formulas, and refusals (documenting read freshness expectations separately for projection delivery and integration tests)—never PR deltas, SQL/Go snippets, or unresolved open decisions. When a bounded context grows large, split by **vertical capability** (`specs/<context>/<capability>.md` alongside `specs/<context>/<capability>.choreo` slices) and link them from `specs/<context>/domain.md`; never pair `.md` files 1:1 with `scenarios/*.choreo`.
   - **Infra spec (`infra.md`, optional):** Add `specs/infra.md` or `specs/<context>/infra.md` only when overriding runtime defaults or pinning non-traceable operational choices (Event-Sourced vs. State-Based persistence per context, broker-routed intra-context policies vs. direct `consumer.Reactor`, broker/DLQ/partitioning profiles, `pg_partman`/snapshot retention, `pgxpool`/PgBouncer sizing, detached read stores, or KMS/KEK profiles).
2. **Build (`domain.md -> spectest` 1:1 traceability):** Implement isolated `<ctx>/domain` models and verify **every** numbered business rule, threshold, and refusal from the governing `domain.md` closure (service, context, linked capability, and journey files) with explicit `spectest` cases in deterministic unit suites.
3. **Integrate & Check:** Wire `<ctx>/infra` (honoring any `specs/**/infra.md` overrides over defaults), composition roots (`bootstrap`), and delivery edges (`http/`, `grpc/`, CLI), passing `go-arch-lint check` and `eventsalsa check-events` (`EVENT001`–`EVENT005`).
4. **Verify & Diff (`.choreo scenario -> WithFlowKey` 1:1 traceability):** Map every `.choreo` `scenario` 1:1 to an integration flow tagged via `choreo.WithFlowKey(ctx, "<scenario>")` (or equivalent `choreo.WithTraceState` test middleware). When `CHOREO_TRACE_OUT` or `CHOREO_RAW_DIR` is set, export live traces via `rec.WriteSnapshotOrRaw(os.Getenv("CHOREO_TRACE_OUT"))`, validate conformance with `choreo verify -spec <specs> -trace <trace.json>`, and run `choreo render`, `choreo diff`, and `choreo check` as CLI/CI steps.

## 2. Tactical Specification Model (`.choreo`)

- **Behavioral oracle, not code generation:** Keep runtime predicates, nested value-object structs, HTTP/gRPC route shapes, SQL codecs, and transaction boundaries in Go, Protobuf, and SQL; express branching in `.choreo` via distinct domain events, command `rejects`, and scenarios.
- **Grammar hygiene (`CHOREO004` / `CHOREO104`):** Keep read-only `projection <Name> { delivery inline|async; on ... }` distinct from side-effecting `policy <Name> { on <Event> { dispatches ...; calls ... } }`, outbound context contracts `on <Event> { publishes <contract> via "<Outbound ACL>" }`, and inbound contract rules `policy <Name> { on contract <contract> via "<Inbound ACL>" { dispatches ... } }`. Bind `public by <Actor>` strictly to external human or partner system roles (splitting commands when actor intentions diverge), and model internal automation with `policy`.
- **External systems (`external`):** Declare third-party APIs, gateways, and webhook senders strictly outside bounded contexts using `external <Name>` (`KindExternal`). Model outbound calls solely on policies (`policy <Name> { on <Event> { calls <External> [via "<Outbound ACL>"] } }`—direct `command -> external` calls fail `CHOREO004`), and model asynchronous inbound callbacks/webhooks as `command <Cmd> public from <External> [via "<Inbound ACL>"]`. Synchronous request/response calls inside a worker belong to the originating flow, while asynchronous webhooks start a separate `flow <ctx>.<Cmd> from <External>` grouped inside the scenario.

```text
actor Guest
external PaymentGateway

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
  command RecordGatewayWebhook public from PaymentGateway via "PaymentGateway Webhook ACL" {
    aggregate Booking
    emits BookingVerified
  }

  on BookingRequested { publishes booking.integration.booking_requested.v1 via "BookingRequested Outbound ACL" }
  policy PaymentPolicy {
    on BookingRequested { calls PaymentGateway via "PaymentGateway Charge ACL" }
  }
}

scenario "happy-booking" {
  flow booking.RequestBooking by Guest -> succeeded {
    reaches booking.BookingRequested
    publishes booking.integration.booking_requested.v1
    calls PaymentGateway
  }
  flow booking.RecordGatewayWebhook from PaymentGateway -> succeeded {
    reaches booking.BookingVerified
  }
}
```

## 3. Domain & CQRS Go Interpretation

1. **Functional `Decider[S, E]` (`eventsalsa.dev/cqrs/persistence`):**
   - Implement pure `Initial(id string) S`, `Evolve(state S, event E) S`, and `Decide(state S, cmd C) ([]E, error)`, returning `nil, nil` on idempotent no-ops so persistence skips empty writes.
   - Verify transitions and exported sentinel `errors.New(...)` rejections deterministically with `spectest.For(t, initial, evolve)`, passing IDs and timestamps via commands.
   - Model reactive business rules—both intra-context event reactions and cross-context notice reactions—as pure domain policy functions returning follow-up commands while keeping broker decoding and bus dispatch inside `<ctx>/infra`.
2. **Backend Persistence Interpretation:**
   - **Event-Sourced (`FromEventRepository` or `cqrspostgres.NewSnapshotAdapter` + `eventsalsa.dev/store`, default Event Sourcing path):** Persist `[]E` into append-only streams using directory-versioned packages (`events/v1`, `v2`, ...) reusing canonical struct names, guarded by `eventsalsa check-events`.
   - **State-Based (`FromStateRepository` + `StateRepository[S]`, or `persistence.NewAdapter` with SQL outbox):** Load current row state, fold `Evolve`, and persist with optimistic row versioning (`WHERE version = $N`); when publishing integration contracts via a transactional SQL outbox (`watermill-sql`), define emitted events under `domain/events/` (with `events/vN` packages for `eventsalsa check-events` coverage) and use `persistence.NewAdapter` inside one `pgx.Tx` so state writes and outbox inserts commit atomically.
3. **CQRS Bus Pipeline & Published Contracts:**
   - Route state mutations via `command.Bus` (`error`) and thin presentation reads via `query.Bus` (`query.Execute[R]`), executing at most one command intent per delivery or inbound ACL request (mutating at most one aggregate per transaction) and never invoking `query.Execute` inside commands, inline projections, event handlers/reactors, or pre-dispatch write delivery endpoints (prior to `command.Bus.Dispatch`).
   - Register and dispatch matching dynamic types (`T` vs `*T`), classify domain and persistence rejections cleanly via `command.Reject(err)` inside `command.WithErrorClassifier`, mount middlewares outermost-first (`command.ObservabilityMiddleware` -> `command.DisallowNestedCommandMiddleware` -> optional inner middlewares -> `command.RetryMiddleware` matching transient faults only -> optional transaction middleware on `command.Bus`; `query.ObservabilityMiddleware` -> `query.DisallowInCommandMiddleware` -> optional read-transaction middleware on `query.Bus`), and keep rejections distinguishable via `command.IsRejected(err)` unless explicitly wrapped behind `WithMaskRejections` / `WithStrictOpaqueDispatch`.
   - Version public contracts (`public/commands`, `public/queries`, `public/events`, topic constants `*.v1` -> `*.v2`, routes) side-by-side without mutating released schemas.

## 4. Reactive Topology & Trace Wiring (`choreo/trace`)

1. **Intra-context policies:** Under Event Sourcing, default to a `consumer.Reactor` (`eventsalsa.dev/consumer`) in `<ctx>/infra` calling the pure domain policy, restoring causation via `cqrspostgres.ContextWithEventCausation` (`eventsalsa.dev/cqrs/persistence/postgres`), and dispatching via `command.Bus`. Route through a broker topic instead only when `specs/**/infra.md` specifies broker partitioning/worker isolation (or on the State-Based SQL outbox path).
2. **Cross-context contracts & causation:** Forward `event_id` and `trace_id` on outbound message metadata (via `consumer.Reactor` relay in Event Sourcing or transactional SQL outbox without Event Sourcing). In receiving `<ctx>/infra` subscribers (Inbound ACLs), translate wire contracts into local domain notices, call the pure domain policy, and restore `TraceID` and `CausationID = event_id` with an empty `CommandID` (`cqrs.WithObservability`) before calling `command.Bus.Dispatch`.
3. **External gateways & webhooks (Outbound & Inbound ACLs):**
   - **Outbound external calls (`policy ... { calls <External> via "<Outbound ACL>" }`):** Implement a production gateway adapter inside `<ctx>/infra` behind a domain-free interface (the Outbound ACL translating domain inputs to wire HTTP/gRPC/SDK calls) using configurable base URLs and `*http.Client` / RPC transports injected from `bootstrap`. Invoke the adapter asynchronously from a `consumer.Reactor` (Event-Sourced default) or broker policy subscriber rather than inside aggregate `Decide` or `command.Handler` write transactions, classifying transient network errors separately from permanent rejections (using `eventsalsa.dev/consumer/failure` `failure.Retryable` / `failure.Permanent` -> DLQ in `consumer.Reactor`, or broker retry/poison filtering in stateful broker workers) and dispatching a follow-up domain command if a synchronous gateway reply alters domain state. Keep production adapters free of test flags or `choreo` imports; in integration tests, wire the real `<ctx>/infra` adapter against a protocol stub (`httptest.Server`) and instrument outbound traffic via `trace.WrapHTTPClient` / `trace.WrapHTTPTransport` or `trace.RunExternalCall`.
   - **Inbound webhooks & callbacks (`command <Cmd> public from <External> via "<Inbound ACL>"`):** Expose a production delivery handler (`http/`, `grpc/`) that authenticates the external sender at the edge (HMAC signatures, timestamp/replay checks—never test bypass headers), translates verified payloads into one `*/public/commands` struct (the Inbound ACL), and calls `command.Bus.Dispatch` relying on command/aggregate idempotency for duplicate deliveries. In integration tests, send signed payloads to the handler wrapped with `trace.ExternalWebhookMiddleware` (and optional `trace.WithExternalExtractor` on `CommandMiddleware` when reading dynamic partners from context), keeping unauthenticated (`401`/`403`) probes untraced when exporting `CHOREO_TRACE_OUT`.
4. **Test-only `choreo/trace` attachment (`*_test.go`):**
   - **Commands & Actors:** `trace.CommandMiddleware` with `trace.WithActorExtractor`.
   - **Events:** `trace.WrapEventStore(rec, "<bc>", rawStore)` for `cqrspostgres` while passing the raw `*storepostgres.Store` to `consumer.New` (requires `EventReader` + `HeadReader`), or `trace.RecordEventEmission` / `trace.RunEventEmission` around State-Based writes.
   - **Projections:** `trace.WrapInlineProjection`, `trace.WrapTxProjection`, or `trace.WrapDetachedProjection`.
   - **Direct `policy` reactors:** `trace.WrapReactor(rec, "<bc>", r, trace.WithPolicyName("<PolicyName>"))`.
   - **External calls & webhooks:** `trace.WrapHTTPClient` / `trace.WrapHTTPTransport` / `trace.RunExternalCall` (`trace.WithOutboundACL`) for policy-initiated external calls; `trace.ExternalWebhookMiddleware` (`trace.WithInboundACL`, `trace.WithWebhookMatcher`, `trace.WithWebhookResolver`) or `trace.RunExternalWebhook` (`trace.WithInboundACL`), plus optional `trace.WithExternalExtractor` on `trace.CommandMiddleware` / `trace.RoutedCommandMiddleware`, for inbound webhooks.
   - **Broker relays & ACLs:** Wrap outbound relay reactors with `trace.WrapReactor(rec, "<bc>", relay, trace.WithReactorAsRelay())`; implement thin test publisher and router wrappers using `choreo.TraceStateFromContext`, `rec.BoundedContext(...).RecordStepCtx`/`RunInStep`, and message headers to emit `BoundaryOutboundACL`, `BoundaryIntegrationEvent`, `BoundaryInboundACL`, and `KindPolicy`. Keep replay, migration, authentication-failure, and stress tests untraced when exporting `CHOREO_TRACE_OUT`.
