---
name: eventsalsa-choreo
addon: choreo
summary: 4-step AI Factory loop, non-generative .choreo specs (input & trace oracle), layout, and test tracing
description: Drive architecture and integration conformance with non-generative .choreo specs (Step 1 input + EVENT005/choreo verify oracle), choreo diff, and test-only trace wrappers.
---

# Choreography Specs & AI Factory Loop (`eventsalsa/choreo`)

Conventions for spec-driven DDD workflows using `.choreo` specifications, live traces, and choreography PR diffs.

1. **4-step AI Factory loop:** (a) **Step 1 (Input spec):** Design structured `.choreo` specs (`choreo fmt -w` + `choreo lint -strict`); (b) **Step 2:** Implement pure domain rules & deterministic `spectest`; (c) **Step 3:** Wire infra/edges and pass `go-arch-lint check` + `forge check-events` (`EVENT005` anchors `.choreo` event parity); (d) **Step 4 (Output conformance oracle):** Run `integration_test/` scenarios exporting `CHOREO_TRACE_OUT` -> `choreo verify -spec <specs> -trace <trace.json>` (keep `choreo render`/`diff`/`check` outside test files).
2. **Non-generative & intentionally loose `.choreo`:** `.choreo` is **not a compiled/code-generating DSL**—it never compiles into Go domain/infra code, Protobuf contracts, or SQL DDL. Deliberately omit runtime boolean guards/payload predicates (`when ...`), full nested value-object struct graphs (`struct { ... }`), HTTP/gRPC route shapes, and concrete storage mechanics; express branching semantics via distinct domain events/scenarios and keep implementation details in Go (`domain/`, `events/vN`), Protobuf, and SQL.
3. **Structured multi-file specs (recommended, not tool-enforced):** Avoid piling everything into one monolithic file or one flat `scenarios.choreo` / `scenarios/` folder. Keep shared `actor` declarations in `specs/actors.choreo`, give each bounded context its own directory (`specs/<context>/<context>.choreo` or split `events.choreo`/`commands.choreo`/`policies.choreo`, or colocated `internal/<mod>/specs/`), scope initiated flows inside `specs/<context>/scenarios/<flow>.choreo`, and reserve `specs/journeys/` for cross-context multi-command sagas.
4. **Strict Event Storming semantics:** Separate `projection <Name> { delivery inline|async; on ... }` from `reactor <Name> { on ... }` (`CHOREO104`/`CHOREO004`), declare `crypto_shred <field>` inside the aggregate block for `@pii`/`@blind_index` events (`CHOREO101`), and bind `public by <Actor>` only to genuine external roles (`CHOREO004`; split unified multi-actor commands when intentions diverge, and model automated reactions via `policy`/`reactor`, never `"TheSystem"`).
5. **Test-only tracing pitfalls:** Attach `choreo/trace` exclusively in test files. `trace.WrapEventStore` implements `store.EventStore` + `StreamReader` only—pass the raw `*storepostgres.Store` to `consumer.New` and the wrapped store to `cqrspostgres`. Pass `trace.WithActorExtractor` on `CommandMiddleware` (fires on root commands only) and keep replay/upcasting tests untraced so `choreo verify` remains scenario-pure.
