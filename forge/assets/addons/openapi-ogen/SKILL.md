---
name: eventsalsa-openapi-ogen
addon: openapi-ogen
summary: OpenAPI contract-first REST handlers via ogen delegating to cqrs/command & cqrs/query
description: Contract-first OpenAPI transport handlers via ogen delegating cleanly to CQRS commands and queries.
---

# Optional Add-On: OpenAPI + `ogen` REST Transport (`openapi-ogen`)

Use OpenAPI 3.x + `ogen` for reflection-free typed REST server/client generation while keeping HTTP transport strictly thin (`FORGE004`).

## 1. Architecture & Generation Layout

- Keep OpenAPI contracts at the edge (e.g., `api/openapi.yaml`) and generate `ogen` server types into `http/oas/` (via `go run` / `go:generate` using your project's active `ogen` dependency).
- Implement thin handler adapters in split per-resource `http/<resource>.go` files implementing the generated `ogen` `Handler` interface.

## 2. Boundary Invariants

1. **Zero Domain or Infra Coupling (`FORGE004`)**:
   - Generated `http/oas/` and `http/` adapters may depend only on `eventsalsa.dev/cqrs/command`, `eventsalsa.dev/cqrs/query`, and `internal/<module>/public/{commands,queries}`.
   - Never import `internal/*/domain`, `internal/*/infra`, or `eventsalsa.dev/choreo` in `http/`.
2. **Commands Are Always Roots of Choreography**:
   - Map incoming OpenAPI requests directly into public CQRS commands (`h.commands.Dispatch(ctx, cmd)`) or read-model queries (`h.queries.Ask(ctx, q)`).
   - Implement `ogen`'s `SecurityHandler` with real credential verification attaching your app-owned principal onto `context.Context` (never accept `X-Test-Actor` bypass headers).
   - Return `202 Accepted` (or resource IDs) for async/state-changing commands and map `command.IsRejected(err)` to HTTP `422 Unprocessable Entity` (or OpenAPI error schema via `NewError`).
3. **Bootstrap Decoupling (`FORGE003`)**:
   - `bootstrap/` returns configured `*command.Bus` and `*query.Bus` instances (plus health/readiness probes); wire the `ogen` server in `cmd/<app>/` or `http/`.
