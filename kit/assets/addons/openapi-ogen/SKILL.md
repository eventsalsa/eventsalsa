---
name: eventsalsa-openapi-ogen
addon: openapi-ogen
summary: Thin OpenAPI + ogen transport handlers delegating cleanly to command.Bus and query.Execute
description: Build contract-first REST handlers via ogen delegating to CQRS command/query boundaries without domain/infra coupling.
---

# OpenAPI + `ogen` REST Transport

Applies when exposing HTTP/REST endpoints via generated `ogen` servers.

1. **Thin, cohesive boundary:** Keep generated `ogen` server types in your HTTP delivery package depending only on `eventsalsa.dev/cqrs/command`, `eventsalsa.dev/cqrs/query`, and published `{commands,queries}` contracts—never import `domain/` or `infra/`. Receive wired buses from the composition root (`bootstrap`), and organize handlers by resource rather than stacking all endpoints in one catch-all file.
2. **Command writes, presentation reads & error responses:** Dispatch writes via `command.Bus.Dispatch(ctx, cmd)` (returning the status defined by the OpenAPI contract and mapping `command.IsRejected(err)` cleanly to `4xx`; define a `default` error response if you want `ogen`'s convenient typed error responses). Execute read endpoints strictly via `query.Execute[R](ctx, qBus, q)` (`cqrs/query`), keeping `query.Bus` presentation-only. Untrusted request decode, validation, and auth failures map to uniform, non-disclosing `4xx` responses (never `500`).
3. **Fail-closed edge security:** Authenticate requests inside `ogen`'s `SecurityHandler` and enforce `401`/`403` before `command.Bus` using real credentials. Because scopeless bearer schemes do not generate per-operation role checks, keep authorization fail-closed in an explicit operation-to-role mapping verified against the generated operations list, and unwrap generated security errors (such as `ogenerrors.SecurityError`) so authentication (`401`) and authorization (`403`) remain distinct responses.
4. **Reproducible server generation:** Pin `ogen` via `go get -tool github.com/ogen-go/ogen/cmd/ogen` and anchor code generation in the HTTP delivery layer with a committed `//go:generate go tool ogen --target <generated-pkg> --package <pkg> --clean <openapi-spec>` directive (targeting a dedicated generated package whenever `--clean` is passed so hand-written handlers are preserved), regenerating via `go generate ./...`.
