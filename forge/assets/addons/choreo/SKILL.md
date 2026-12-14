---
name: eventsalsa-choreo
addon: choreo
summary: Spec-driven 4-step AI Factory loop, structured .choreo specs, actor modeling, and scenario tracing
description: Drive architecture and integration conformance with .choreo specs, choreo verify/diff, and test-only trace wrappers.
---

# Choreography Specs & AI Factory Loop (`eventsalsa/choreo`)

Enable for spec-driven DDD workflows using `.choreo` specifications, live traces, and choreography PR diffs.

1. **4-step AI Factory loop:** (a) Design structured `.choreo` specs (`choreo fmt -w` + `choreo lint -strict`); (b) Implement pure domain rules & deterministic `spectest`; (c) Wire infra/edges and pass `forge check-arch` + `forge check-events`; (d) Run integration scenarios exporting `CHOREO_TRACE_OUT` -> `choreo verify -spec <specs> -trace <trace.json>` (keep `choreo render`/`diff`/`check` outside test files).
2. **Structured multi-file specs (recommended, not tool-enforced):** Avoid piling everything into one monolithic file or one flat `scenarios.choreo` / `scenarios/` folder. Keep shared `actor` declarations in `specs/actors.choreo`, give each bounded context its own directory (`specs/<context>/<context>.choreo` or split `events.choreo`/`commands.choreo`/`policies.choreo`, or colocated `internal/<mod>/specs/`), scope initiated flows inside `specs/<context>/scenarios/<flow>.choreo`, and reserve `specs/journeys/` for cross-context multi-command sagas.
3. **Strict Event Storming semantics:** Separate `projection <Name> { delivery inline|async; on ... }` from `reactor <Name> { on ... }` (`CHOREO104`/`CHOREO004`), declare `crypto_shred <field>` inside the aggregate block for `@pii`/`@blind_index` events (`CHOREO101`), and bind `public by <Actor>` only to genuine external roles (`CHOREO004`; split unified multi-actor commands when intentions diverge, and model automated reactions via `policy`/`reactor`, never `"TheSystem"`).
4. **Test-only tracing pitfalls (`FORGE005`):** Attach `choreo/trace` exclusively in tests. `trace.WrapEventStore` implements `store.EventStore` + `StreamReader` only—pass the raw `*storepostgres.Store` to `consumer.New` and the wrapped store to `cqrspostgres`. Pass `trace.WithActorExtractor` on `CommandMiddleware` (fires on root commands only) and keep replay/upcasting tests untraced so `choreo verify` remains scenario-pure.
