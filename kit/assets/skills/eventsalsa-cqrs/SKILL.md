---
name: eventsalsa-cqrs
description: Write/read bus separation (command.Bus vs. query.Bus), concrete type matching, rejection classification, causation propagation, versioned public contracts, and ACLs.
---

# Tactical CQRS Buses & Public Contracts (`eventsalsa-cqrs`)

Standardizes command/query pipelines, rejection handling, causation restoration, and immutable published contracts across delivery edges and `<ctx>/infra/cqrs/`. Note that `eventsalsa.dev/cqrs/persistence`, `eventsalsa.dev/cqrs/persistence/postgres`, and `eventsalsa.dev/choreo/trace` are standalone Go modules rather than packages inside `eventsalsa.dev/cqrs` or `eventsalsa.dev/choreo`—fetch them explicitly with `go get`.

## 1. Write/Read Separation & Concrete Type Matching

- **Commands mutate (`command.Bus` -> `error`):** Execute at most one command intent per delivery or inbound ACL request, committing at most one aggregate mutation per transaction.
- **Queries read (`query.Bus` -> `query.Execute[R]`):** Serve presentation, API, and reporting reads solely via `query.Bus`. Never invoke `query.Execute` or rely on async/presentation read models for write invariants; enforce genuine set-based or cross-aggregate constraints inside the write transaction via DB constraints, reservation tables, or same-transaction inline lookup tables.
- **Exact type matching:** Register and dispatch matching concrete Go types (`T` vs. `*T`) across both buses—never mix value registration with pointer dispatch or vice versa.
- **Explicit read transactions:** Open read transactions explicitly inside query handlers; never store transactions in `context.Context`.
- **Typed projection decoding:** When `eventmap-gen` is configured, prefer decoding persisted events in projections through the generated `event_mapping.gen.go` / codec and switching on concrete Go types (`switch ev := decoded.(type)`) rather than raw `event.EventType` switches or ad-hoc `json.Unmarshal(event.Payload, ...)` wire structs, which drift on schema evolution and bypass field-level encryption codecs.

## 2. Middleware Pipelines, Rejections & Edge Auth

1. **Command bus ordering (outermost first):** `command.ObservabilityMiddleware` -> `command.DisallowNestedCommandMiddleware` (prevents `command.Handler` -> `command.Bus.Dispatch`) -> optional inner middlewares (including test-only tracing wrappers from `*_test.go`) -> `command.RetryMiddleware` (transient concurrency/transport faults only, never business rejections).
2. **Query bus ordering (outermost first):** `query.ObservabilityMiddleware` -> `query.DisallowInCommandMiddleware` (blocks `query.Execute` inside active command execution scopes).
3. **Rejection classification:** Classify expected domain and persistence refusals centrally via `command.Reject(err)` inside `command.WithErrorClassifier` so delivery edges and broker retry filters distinguish business refusals via `command.IsRejected(err)` (unless explicitly wrapped behind `WithMaskRejections` or `WithStrictOpaqueDispatch`).
4. **Edge authentication:** Authenticate and authorize callers (including webhook signature/replay verification) at the delivery edge before `command.Bus.Dispatch`; never add test-only authentication bypasses to production handlers.

## 3. Causation Propagation

- Forward canonical message metadata (`eventsalsa.dev/cqrs/messaging`: `MetaKind`, `MetaScope`, `MetaType`, `MetaBC`, `MetaContentType`, `MetaTraceID`, `MetaCausationID`, `MetaEventID`, and `MetaEncryption`/`MetaEnc*` — see `eventsalsa-watermill`) on outbound broker messages (or event metadata for direct reactors).
- In inbound ACL subscribers and policy drivers, restore `TraceID` and `CausationID = event_id` with an empty `CommandID` via `cqrs.WithObservability` before calling `command.Bus.Dispatch` so `command.ObservabilityMiddleware` generates a fresh `CommandID` while keeping causal lineage intact.

## 4. Immutable Versioned Contracts & ACLs

- **Public surface (`<ctx>/public/{commands,queries,events}`):** Version command/query contracts, integration event payloads, and topic constants (`<ctx>.integration.<event>.v1`, `v2`, ...) side-by-side without mutating released schemas.
- **ACLs & duplicate safety:** Translate settled module events into `*/public/events` or third-party requests via Outbound ACLs, and translate external contracts or verified webhooks into local domain notices or one `*/public/commands` struct via Inbound ACLs (relying on aggregate/command idempotency for duplicate deliveries).
- **Package placement (`eventsalsa-boundaries`):** Place `command.Handler`/`query.Handler` wiring, error classification, and thin `*/public/{commands,queries}` -> `domain` contract adapters inside `<ctx>/infra/cqrs/`. Intra-BC policies dispatch `domain` commands directly onto `command.Bus` without contract translation or ACL wrappers.

## 5. Async Policy Ordering

- **Ordering race:** When Command A mutates Aggregate 1 and emits an event triggering an async policy to mutate Aggregate 2, an immediate follow-up Command B on Aggregate 1 can execute before the async policy finishes. Applying the delayed transition from A after B leaves Aggregate 2 stuck in a stale state.
- **Standard mitigations:** Design cross-aggregate workflows to tolerate out-of-order and delayed delivery via one or more of:
  - **Idempotent, state-guarded transitions:** Guard Aggregate 2 transitions on current state or eligibility so stale or replayed events become safe no-ops rather than overwriting newer state.
  - **Ordering/version checks with DB locking:** Propagate the source aggregate version or sequence number on the emitted event and serialize competing updates with database locking (e.g., `SELECT ... FOR UPDATE`) or conditional writes (`WHERE source_version < $N`) so older transitions cannot regress newer state.
  - **Superseding pending transitions in the follow-up workflow:** Complete, cancel, or supersede pending transitions cleanly inside the follow-up command workflow (or its resulting policy) so Aggregate 2 converges to the terminal state regardless of delivery order.
