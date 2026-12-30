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

- **Versioned contract surface (`<ctx>/public/{commands,queries,events}/v1/`):** Introduce new versions (`v1`, `v2`, ...) side-by-side without mutating released schemas. Keep internal policy-only commands out of `public/commands/`. Keep `public/errors.go` as a compact stdlib-only error contract mapped centrally in `<ctx>/infra/cqrs/` (preferring coarse boundary sentinels over 1:1 clones of every internal sentinel). Reserve `topics.go` (`public/topics.go` or `public/events/vN/topics.go`) strictly for published cross-context integration contract topics (keep internal command and DLQ topics in `<ctx>/infra/messaging/`).
- **Contract consistency:** Use one uniform format across all three contract categories—all-Protobuf when `proto-buf` is enabled, or vanilla Go structs otherwise (no accidental hybrid).
- **ACLs & intra-BC policies:** Cross-context contracts and verified webhooks pass through Outbound/Inbound ACLs (translating into local notices or one command struct, relying on aggregate idempotency for duplicate deliveries). Intra-context policies dispatch `domain` commands directly onto `command.Bus` without contract translation.
- **Dual-entry commands (domain core + Inbound ACL):** When both delivery edges (`public/`) and intra-BC policy reactors (`domain`) dispatch a command, keep `FooHandler` (`command.Handler[domain.Foo]`) as the core and put public-contract translation in an Inbound ACL (`FooACL` implementing `command.Handler[*commandsv1.Foo]`) that validates wire shape, opens any sealed payloads, and delegates directly to `a.inner.Handle(ctx, domainCmd)` inside the same command scope (avoiding nested-bus rejections and double retries). Register both on `command.Bus` so intra-BC reactors dispatch `domain.Foo` directly while delivery edges dispatch `*commandsv1.Foo` strictly through `public/`. Because `RetryMiddleware` wraps `FooACL.Handle`, classify wire-validation and deterministic payload-unsealing failures as permanent refusals (never retried), and keep `FooACL` translation idempotent since transient retries on `a.inner.Handle` re-enter `FooACL.Handle` (consider caching if opening sealed payloads hits a KMS).
- **Causation propagation:** Forward trace, causation, and event IDs across hops; restore `TraceID` and `CausationID = eventID` with empty `CommandID` via `cqrs.WithObservability` before dispatching follow-up commands so the bus mints a fresh `CommandID`.
- **Standalone Go modules:** `eventsalsa.dev/cqrs/persistence`, `eventsalsa.dev/cqrs/persistence/postgres`, and `eventsalsa.dev/choreo/trace` are standalone modules—fetch them explicitly with `go get`.
- **Reference example:** Read [`references/cqrs.md`](references/cqrs.md) for verified `Decider`, `spectest`, bus middleware wiring, and dual-entry Inbound ACL patterns.
