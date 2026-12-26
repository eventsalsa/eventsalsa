---
name: eventsalsa-cqrs
description: Write/read bus separation (command.Bus vs. query.Bus), concrete type matching, rejection classification, causation propagation, versioned public contracts, and ACLs.
---

# Tactical CQRS Buses & Public Contracts (`eventsalsa-cqrs`)

Standardizes command/query pipelines, rejection handling, causation restoration, and immutable published contracts across delivery edges and `<ctx>/infra/cqrs/`. Note that `eventsalsa.dev/cqrs/persistence`, `eventsalsa.dev/cqrs/persistence/postgres`, and `eventsalsa.dev/choreo/trace` are standalone Go modules rather than packages inside `eventsalsa.dev/cqrs` or `eventsalsa.dev/choreo`—fetch them explicitly with `go get`.

## 1. Write/Read Separation & Concrete Type Matching

- **Commands mutate (`command.Bus` -> `error`):** Execute at most one command intent per delivery or inbound ACL request, committing at most one aggregate mutation per transaction. Mutating a second aggregate's own table or stream directly via SQL, sibling repository helpers, or transaction hooks/callbacks (`AfterSave`, etc.) bypasses that aggregate's `Decider`, OCC, and choreography tracing—distinguish this from DB uniqueness/reservation tables and same-transaction inline read models.
- **Queries read (`query.Bus` -> `query.Execute[R]`):** Serve presentation, API, and reporting reads solely via `query.Bus`. Never invoke `query.Execute` or rely on async/presentation read models for write invariants; enforce genuine set-based or cross-aggregate constraints inside the write transaction via DB constraints, reservation tables, or same-transaction inline lookup tables.
- **Exact type matching:** Register and dispatch matching concrete Go types (`T` vs. `*T`) across both buses—never mix value registration with pointer dispatch or vice versa.
- **Explicit read transactions:** Open read transactions explicitly inside query handlers; never store transactions in `context.Context`.
- **Typed projection decoding:** When `eventmap-gen` is configured, prefer decoding persisted events in projections through the generated `event_mapping.gen.go` / codec and switching on concrete Go types (`switch ev := decoded.(type)`) rather than raw `event.EventType` switches or ad-hoc `json.Unmarshal(event.Payload, ...)` wire structs, which drift on schema evolution and bypass field-level encryption codecs.

## 2. Middleware Pipelines, Rejections & Edge Auth

1. **Command bus ordering (outermost first):** `command.ObservabilityMiddleware -> command.DisallowNestedCommandMiddleware -> [optional inner / test trace middleware] -> command.ErrorClassifierMiddleware -> command.RetryMiddleware` (`DisallowNestedCommandMiddleware` prevents `command.Handler` -> `command.Bus.Dispatch`; `RetryMiddleware` retries transient concurrency/transport faults only, never business rejections).
2. **Query bus ordering (outermost first):** `query.ObservabilityMiddleware` -> `query.DisallowInCommandMiddleware` (blocks `query.Execute` inside active command execution scopes).
3. **Rejection classification:** Classify expected domain and persistence refusals centrally via `command.Reject(err)` inside `command.ErrorClassifierMiddleware` so delivery edges and broker retry filters distinguish business refusals via `command.IsRejected(err)` (unless explicitly wrapped behind `WithStrictOpaqueDispatch`).
4. **Edge authentication:** Authenticate and authorize callers (including external ingress credential, signature, and replay verification) at the delivery edge before `command.Bus.Dispatch`; never add test-only authentication bypasses to production handlers.
5. **Outward error opacity & protocol decoupling:** Keep internal errors explicit for domain logic, internal logs, and traces, while mapping untrusted edge failures to uniform, non-disclosing external responses so callers cannot probe credentials or internal state. Translate internal outcomes (accepted, domain refusal, idempotent no-op, infrastructure fault) to the transport or external provider's protocol contract strictly at the delivery or ingress adapter (documenting non-standard response contracts in `specs/**/infra.md` or API specs), keeping transport acknowledgement rules out of domain logic and choreography tracing.

## 3. Causation Propagation

- Forward canonical message metadata (`eventsalsa.dev/cqrs/messaging`: `MetaKind`, `MetaScope`, `MetaType`, `MetaBC`, `MetaContentType`, `MetaTraceID` / `eventsalsa_trace_id`, `MetaCausationID` / `eventsalsa_causation_id`, `MetaEventID` / `eventsalsa_event_id`, and `MetaEncryption`/`MetaEnc*` — see `eventsalsa-watermill`) on outbound broker messages (or event metadata for direct reactors).
- In inbound ACL subscribers and policy drivers, restore `TraceID` and `CausationID = meta[messaging.MetaEventID]` with an empty `CommandID` via `cqrs.WithObservability` before calling `command.Bus.Dispatch` so `command.ObservabilityMiddleware` generates a fresh `CommandID` while keeping causal lineage intact.

## 4. Immutable Versioned Contracts & ACLs

- **Public surface (`<ctx>/public/{commands,queries,events}`):** Version command/query contracts, integration event payloads, and topic constants (`<ctx>.integration.<event>.v1`, `v2`, ...) side-by-side without mutating released schemas. When `proto-buf` is active, define all three (`commands`, `queries`, `events`) in `.proto` under `contracts/protos/<ctx>/{commands,queries,events}/v1/` and generate Go stubs into `<ctx>/public/{commands,queries,events}/v1/` (relying on `.proto` package versioning `.v1`, `.v2` and omitting redundant `V1`/`V2` suffixes from message names); use vanilla Go structs across all three only when `proto-buf` is not active (no accidental hybrid). Keep internal policy-only commands out of `public/commands/`.
- **`public/errors.go` & `topics.go`:** Keep `public/errors.go` as a compact BC Go error contract translated in `<ctx>/infra/cqrs/` via `command.ErrorClassifierMiddleware`, preferring coarse public boundary sentinels over 1:1 clones of every internal domain error. Reserve `topics.go` (`public/topics.go` or `public/events/vN/topics.go`) strictly for published cross-BC integration contract topics (keep internal command topics and DLQ topics inside `<ctx>/infra/messaging/`).
- **ACLs & duplicate safety:** Translate settled module events into `*/public/events` or third-party requests via Outbound ACLs, and translate external contracts or verified webhooks into local domain notices or one `*/public/commands` struct via Inbound ACLs (relying on aggregate/command idempotency for duplicate deliveries).
- **Package placement (`eventsalsa-boundaries`):** Place `command.Handler`/`query.Handler` wiring, error classification (`command.ErrorClassifierMiddleware`), and thin `*/public/{commands,queries}` -> `domain` contract adapters inside `<ctx>/infra/cqrs/`. Intra-BC policies dispatch `domain` commands directly onto `command.Bus` without contract translation or ACL wrappers.
