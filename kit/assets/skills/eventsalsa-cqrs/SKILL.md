---
name: eventsalsa-cqrs
description: Write/read bus separation (command.Bus vs. query.Bus), concrete type matching, middleware ordering, rejection classification, causation propagation, versioned public contracts, and ACLs.
---

# Tactical CQRS Buses & Public Contracts (`eventsalsa-cqrs`)

Standardizes command/query pipelines, rejection handling, causation restoration, and immutable published contracts across delivery edges and `<ctx>/infra`.

## 1. Write/Read Separation & Concrete Type Matching

- **Commands mutate (`command.Bus` -> `error`):** Execute at most one command intent per delivery or inbound ACL request, committing at most one aggregate mutation per transaction (plus optional same-transaction inline projections).
- **Queries read (`query.Bus` -> `query.Execute[R]`):** Serve presentation, API, and reporting reads solely via `query.Bus`. Never invoke `query.Execute` inside `command.Handler`s, inline projections, event handlers/reactors, or write delivery entrypoints prior to `command.Bus.Dispatch`; load authoritative write state inside the command/event boundary.
- **Exact type matching:** Register and dispatch matching concrete Go types (`T` vs. `*T`) across both buses—never mix value registration with pointer dispatch or vice versa.
- **Explicit read transactions:** Open read transactions explicitly inside query handlers (never via `context.Context` transaction wrappers).

## 2. Middleware Pipelines & Rejections

1. **Command bus ordering (outermost first):**
   - `command.ObservabilityMiddleware`
   - `command.DisallowNestedCommandMiddleware` (prevents `command.Handler` -> `command.Bus.Dispatch`)
   - optional inner middlewares (including test-only tracing wrappers injected from `*_test.go`)
   - `command.RetryMiddleware` (retrying transient concurrency/transport faults only)
2. **Query bus ordering (outermost first):**
   - `query.ObservabilityMiddleware`
   - `query.DisallowInCommandMiddleware` (blocks `query.Execute` inside active command execution scopes)
3. **Rejection classification:** Classify expected domain and persistence refusals centrally via `command.Reject(err)` inside `command.WithErrorClassifier` so delivery edges and broker retry filters distinguish business refusals via `command.IsRejected(err)` (unless explicitly wrapped behind `WithMaskRejections` or `WithStrictOpaqueDispatch`).
4. **Edge authentication:** Authenticate callers and verify authorization at delivery entrypoints (HTTP, gRPC, CLI, and inbound webhooks via signature/replay checks) strictly before calling `command.Bus.Dispatch`—never accept test bypass headers in production handlers.

## 3. Causation Propagation

- Forward `event_id` and `trace_id` on outbound message metadata (or event metadata for direct reactors).
- In inbound ACL subscribers and policy drivers, restore `TraceID` and `CausationID = event_id` with an empty `CommandID` via `cqrs.WithObservability` before calling `command.Bus.Dispatch` so `command.ObservabilityMiddleware` generates a fresh `CommandID` while keeping causal lineage intact.

## 4. Immutable Versioned Contracts & ACLs

- **Public surface (`<ctx>/public/{commands,queries,events}`):** Expose versioned command/query contracts, integration event payloads, and topic constants (`<ctx>.integration.<event>.v1`, `v2`, ...) without mutating released schemas. Introduce `v2` side-by-side during transition periods.
- **Outbound & Inbound ACLs:**
  - **Outbound ACL:** Translates settled module events into published `*/public/events` contracts or third-party external gateway requests (HTTP/gRPC/SDK calls behind a domain-free interface injected from `bootstrap`).
  - **Inbound ACL:** Translates external integration contracts (or verified webhook payloads at delivery edges) into local domain notices or one `*/public/commands` struct before dispatching via `command.Bus`, relying on aggregate/command idempotency for duplicate deliveries.
- **Package placement (`eventsalsa-boundaries`):** Place `command.Handler`/`query.Handler` wiring, error classification, and thin `*/public/{commands,queries}` -> `domain` contract adapters inside `<ctx>/infra/cqrs/`. Intra-BC policies dispatch `domain` commands directly onto `command.Bus` without contract translation or ACL wrappers.
