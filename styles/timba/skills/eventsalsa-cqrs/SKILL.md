---
name: eventsalsa-cqrs
description: Interpret commands, events, policies, queries, rejections, causation, ACLs, and versioned public contracts in Go using pure Decider models, spectest, command.Bus, and query.Bus.
---

# Domain Logic, CQRS Buses & Public Contracts (`eventsalsa-cqrs`)

Interprets tactical `command`, `event`, `policy`, `projection` read surfaces, `contract`, and `actor` / `external` boundaries into pure Go domain models, CQRS execution pipelines, and immutable public contracts.

## 1. Pure Domain Models & `spectest`

- **Functional `Decider[S, E]`:** Implement pure `Initial(id string) S` and `Evolve(state S, event E) S` paired with per-command `decide(state S, cmd C) ([]E, error)`. Keep `<ctx>/domain` pure Go stdlib (plus own subpackages such as `events/vN/` and optional tiny immutable `shared` primitives), injecting IDs and timestamps via commands for determinism. Return `nil, nil` on idempotent no-ops so persistence skips empty writes.
- **Exported sentinels & pure policies:** Declare business refusals as exported sentinel errors distinct from infrastructure faults (never leaking transport status codes). Pure policies map events or translated contract notices to zero or more follow-up intents; decoding, dispatch, and transport live in `<ctx>/infra/`.
- **1:1 `spectest` traceability:** Verify every plain numbered rule, threshold, formula, idempotent no-op, and refusal in the governing `domain.md` closure in memory via `spectest.For(t, initial, evolve)`.

## 2. Bus Separation, Pipelines & Edge Opacity

- **Write/read separation & exact type matching:** Mutate state exclusively via `command.Bus` (one command intent per request; at most one aggregate mutated per transaction) and serve reads via `query.Bus` (`query.Execute[R]`) using explicit read transactions (see `eventsalsa-query-builder` for dynamic read queries)—never invoke `query.Execute` or rely on async read models for write invariants. Register and dispatch exact matching concrete Go types (`T` vs `*T`).
- **Command pipeline contract (outermost-first):** `ObservabilityMiddleware -> DisallowNestedCommandMiddleware -> [optional inner / test trace] -> ErrorClassifierMiddleware -> RetryMiddleware`. Classify expected domain/persistence refusals centrally with `command.Reject` inside `ErrorClassifierMiddleware` so retries run on transient infrastructure faults only, never business refusals (`command.IsRejected(err)`).
- **Query pipeline contract (outermost-first):** `ObservabilityMiddleware -> DisallowInCommandMiddleware`.
- **Edge trust boundary:** Authenticate and authorize callers (and verify external ingress credentials, signatures, and replay windows) before `command.Bus.Dispatch` with zero test bypasses. Keep internal errors explicit for logs and traces while mapping untrusted edge failures to uniform, non-disclosing external responses. Translate domain outcomes to transport/provider protocol contracts strictly at the delivery or ingress adapter.

## 3. Immutable Versioned `public/` Contracts, ACLs & Causation

- **Versioned contract layout & mirroring (`<ctx>/public/{commands,queries,events}/v1/`):** Introduce new versions (`v1`, `v2`, ...) side-by-side without mutating released schemas. Keep internal policy-only commands out of `public/commands/` (they live solely in `<ctx>/infra/commands/`). Mirror `<ctx>/public/{commands,queries}/vN/` with handlers in `<ctx>/infra/public/{commands,queries}/vN/` (command/query handlers only; outbound event-to-contract publishing stays in `reactors/` / `messaging/`).
- **Errors & topics hygiene:** Keep `public/errors.go` as a compact stdlib-only error contract mapped centrally in `<ctx>/infra/commands/errors.go` (preferring coarse boundary sentinels over 1:1 clones of every internal sentinel). Reserve `topics.go` (`public/topics.go` or `public/events/vN/topics.go`) strictly for published cross-context integration contract topics (keep internal command and private intra-BC topics in `<ctx>/infra/messaging/`).
- **Contract consistency:** Use one uniform format across all three contract categories—all-Protobuf per `eventsalsa-proto-buf` (no accidental Go/Proto hybrid).
- **ACLs & intra-BC policies:** Cross-context contracts and verified webhooks pass through Outbound/Inbound ACLs (translating into local notices or one command struct, relying on aggregate idempotency for duplicate deliveries). Intra-context policies dispatch `domain` commands directly onto `command.Bus` without contract translation.
- **Dual-entry & single-entry commands:**
  - *Core + versioned public handler:* When both delivery edges (`public/`) and intra-BC policy reactors (`domain`) dispatch a command, keep `<ctx>/infra/commands/` (`commands.PlaceOrderHandler` implementing `command.Handler[domain.PlaceOrder]`) as the core and place public-contract handling in `<ctx>/infra/public/commands/vN/` (`vN.PlaceOrderHandler`—aliased e.g. `commandshandlersv1.PlaceOrderHandler` when imported beside `commands`—implementing `command.Handler[*commandsvN.PlaceOrder]`). Validate wire shape, open any sealed payloads, and delegate directly to `inner.Handle(ctx, domainCmd)` inside the same command scope (avoiding nested-bus rejections and double retries).
  - *Dual bus registration:* Register both handlers on `command.Bus` so intra-BC reactors dispatch `domain.PlaceOrder` directly while delivery edges dispatch `*commandsvN.PlaceOrder` strictly through `public/`.
  - *Retries & idempotency:* Because `RetryMiddleware` wraps the outer `public/commands/vN` handler, classify wire-validation and deterministic payload-unsealing failures as permanent refusals (never retried), and keep translation idempotent since transient retries on `inner.Handle` re-enter it (consider caching if opening sealed payloads hits a KMS).
  - *Single-entry & dependency direction:* Single-entry external-only commands may handle directly in `<ctx>/infra/public/commands/vN/` without a redundant domain wrapper. Never invert the dependency direction: an `infra/commands/` handler must not wrap or delegate to an `infra/public/commands/vN/` handler, because `public/commands/vN/` exists solely to translate inbound contracts from outside the boundary into domain commands.
- **Causation propagation:** Forward trace, causation, and event IDs across hops; restore `TraceID` and `CausationID = eventID` with empty `CommandID` via `cqrs.WithObservability` before dispatching follow-up commands so the bus mints a fresh `CommandID`.
- **Standalone Go modules:** `eventsalsa.dev/cqrs/persistence`, `eventsalsa.dev/cqrs/persistence/postgres`, and `eventsalsa.dev/choreo/trace` are standalone modules—fetch them explicitly with `go get`.
- **Reference example:** Read [`references/cqrs.md`](references/cqrs.md) for verified `Decider`, `spectest`, bus middleware wiring, and dual-entry public handler patterns.
