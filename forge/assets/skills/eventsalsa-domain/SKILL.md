---
name: eventsalsa-domain
description: Pure functional Decider design, plain sentinel rejections, domain policies, and deterministic eventsalsa/spectest suites.
---

# Pure Go Domain Modeling & `spectest`

Keep `domain` packages free of databases, brokers, transports, and infrastructure SDKs.

1. **Functional `Decider[S, E]` shape:** Implement pure functions `Initial(id string) S`, `Evolve(state S, event E) S`, and `Decide(state S, cmd C) ([]E, error)`. `persistence.Decider[S, E]` shares the exact same contract as `spectest.For(t, initial, evolve)`.
2. **One command -> one aggregate:** Scope every command and `Decide` handler strictly to a single aggregate instance/stream (`S`). Never write multi-aggregate commands or rely on caller/handler orchestration across aggregates—coordinate multi-aggregate workflows exclusively via committed domain events and eventual policies/reactors issuing follow-up commands.
3. **Idempotent no-ops:** Return `nil, nil` (or an empty slice) from `Decide` when a valid state transition emits no change so persistence layers skip writes cleanly.
4. **Plain sentinel rejections & policies:** Define domain refusals as exported `errors.New(...)` sentinels classified centrally on `command.Bus`—never attach classification methods to domain types. Express cross-boundary reactions as pure policy functions mapping local notice structs to local commands.
5. **Deterministic `spectest` verification:** Verify valid transitions (`Then`) and sentinel rejections (`ThenErrorIs`) in memory. Inject timestamps and IDs via commands instead of calling `time.Now()` inside domain logic so `reflect.DeepEqual` assertions hold; pass the inner `t` to `spectest.For` inside parallel `t.Run` subtests.
6. **Versioned domain events:** When modeling domain events, isolate immutable event versions inside versioned Go packages (`events/v1`, `events/v2`, ...) reusing the canonical struct name rather than suffixing struct names (`V2`). Never break committed event wire keys or types in place—introduce `v(N+1)` and verify compatibility with `forge check-events`.
