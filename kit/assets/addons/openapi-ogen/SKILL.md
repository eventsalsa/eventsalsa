---
name: eventsalsa-openapi-ogen
addon: openapi-ogen
summary: Thin contract-first OpenAPI + ogen REST handlers delegating to command.Bus and query.Execute
description: Interpret REST actor/external edges as contract-first ogen handlers delegating cleanly to CQRS buses with fail-closed auth and opaque 4xx responses.
---

# OpenAPI + `ogen` REST Transport (`openapi-ogen`)

Delivery-edge interpretation for HTTP/REST endpoints generated with `ogen`.

1. **Thin, cohesive delivery boundary:** Depend only on `eventsalsa.dev/cqrs/command`, `eventsalsa.dev/cqrs/query`, and `*/public` contracts—never import `domain/` or `infra/`. Receive wired buses from `bootstrap`, and organize handlers by resource rather than stacking all endpoints in one file.
2. **Write/read delegation & opaque error responses:** Dispatch writes via `command.Bus.Dispatch` and execute presentation reads via `query.Execute[R]`. Map business refusals (`command.IsRejected`) and all untrusted request decode, validation, and auth failures to uniform, non-disclosing `4xx` responses (never `500`).
3. **Fail-closed edge security:** Enforce authentication and explicit operation-to-role authorization in `ogen`'s security handler before `command.Bus`, keeping `401` (unauthenticated) distinct from `403` (unauthorized). Because scopeless bearer schemes do not generate per-operation role checks, verify explicit operation-to-role coverage against the full generated operations list and unwrap security errors so `401` and `403` stay distinct.
4. **Reproducible generation:** Pin `ogen` via `go.mod` `tool` directives (stable release) and commit `//go:generate go tool ogen ... --clean` targeting a dedicated generated package so hand-written handlers are preserved across `go generate ./...`.
