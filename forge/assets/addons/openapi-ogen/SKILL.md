---
name: eventsalsa-openapi-ogen
addon: openapi-ogen
summary: Thin OpenAPI + ogen transport handlers delegating cleanly to command.Bus and query.Execute
description: Build contract-first REST handlers via ogen delegating to CQRS command/query boundaries without domain/infra coupling.
---

# OpenAPI + `ogen` REST Transport

Enable when exposing HTTP/REST endpoints via generated `ogen` servers.

1. **Thin boundary (`FORGE003`, `FORGE004`):** Generate `ogen` server types under `http/` (checked by `FORGE004`) depending only on `eventsalsa.dev/cqrs/command`, `eventsalsa.dev/cqrs/query`, and published `public/{commands,queries}` contracts—never import `domain/`, `infra/`, or `eventsalsa.dev/choreo`. `bootstrap/` exposes buses rather than importing `net/http`.
2. **Command writes & presentation reads:** Dispatch writes via `command.Bus.Dispatch(ctx, cmd)` (returning `202`/`201` as designed and mapping `command.IsRejected(err)` cleanly to `4xx`/`422`). Execute read endpoints strictly via `query.Execute[R](ctx, qBus, q)` (`cqrs/query`), keeping `query.Bus` presentation-only.
3. **Edge security:** Authenticate requests inside `ogen`'s `SecurityHandler` and enforce `401`/`403` before `command.Bus` using real credentials (no test-only override headers in production transport handlers).
