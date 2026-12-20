---
name: eventsalsa-openapi-ogen
addon: openapi-ogen
summary: Thin OpenAPI + ogen transport handlers delegating cleanly to command.Bus and query.Execute
description: Build contract-first REST handlers via ogen delegating to CQRS command/query boundaries without domain/infra coupling.
---

# OpenAPI + `ogen` REST Transport

Applies when exposing HTTP/REST endpoints via generated `ogen` servers.

1. **Thin boundary:** Keep generated `ogen` server types in your HTTP delivery package depending only on `eventsalsa.dev/cqrs/command`, `eventsalsa.dev/cqrs/query`, and published `{commands,queries}` contracts—never import `domain/` or `infra/`. Receive wired buses from the composition root (`bootstrap`).
2. **Command writes & presentation reads:** Dispatch writes via `command.Bus.Dispatch(ctx, cmd)` (returning the status defined by the OpenAPI contract and mapping `command.IsRejected(err)` cleanly to `4xx`). Execute read endpoints strictly via `query.Execute[R](ctx, qBus, q)` (`cqrs/query`), keeping `query.Bus` presentation-only.
3. **Edge security:** Authenticate requests inside `ogen`'s `SecurityHandler` and enforce `401`/`403` before `command.Bus` using real credentials.
4. **Reproducible server generation:** Anchor `ogen` code generation in the HTTP delivery layer with a committed `//go:generate go run github.com/ogen-go/ogen/cmd/ogen --target <generated-pkg> --package <pkg> --clean <openapi-spec>` directive (or `go tool ...`, targeting a dedicated generated package whenever `--clean` is passed so hand-written handlers are preserved), and regenerate via `go generate ./...`.
