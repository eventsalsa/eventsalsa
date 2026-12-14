---
name: eventsalsa-cqrs
description: Separate command.Bus writes from presentation-only query.Execute reads, error classification, middleware order, and causal observability.
---

# CQRS Boundaries, Classification & Observability

1. **Strict presentation vs write split:** `command.Bus` handles business rules and state writes inside authoritative repository/stream transactions. `query.Bus` (`query.Execute[R](ctx, bus, q)`) serves only disposable UI/API/report reads—never invoke `query.Bus` from command handlers, subscribers, or reactors.
2. **Exact handler registration:** `command.Register` and `query.Register` match exact dynamic concrete types (`T` vs `*T`); never register interface types or dispatch nil/typed-nil pointers.
3. **Error classification & passthrough:** Configure `command.WithErrorClassifier` to wrap domain refusals with `command.Reject(err)` so callers (`http/`, `WithOnRejected`, outer broker DLQ/retry filters) observe `command.IsRejected(err)`. Because `WithErrorClassifier` runs after bus middlewares return, set `command.RetryMiddleware`'s `RetryIf` to explicitly match transient faults only. Keep default passthrough on `command.NewBus` unless opting into `command.WithMaskRejections` or `command.WithStrictOpaqueDispatch`.
4. **Middleware & causal lineage:** Mount `command.ObservabilityMiddleware` outside `command.RetryMiddleware`, with optional transaction middleware inside so retries share one `CommandID` on a fresh transaction. Keep intra-module commands synchronous on `command.Bus`; across modules, publish integration contracts and restore incoming `TraceID` + `CausationID` (`event_id`) with an empty `CommandID` before dispatching downstream commands.
5. **Versioned public contracts (all types):** Explicitly version every public contract category (`public/commands`, `public/queries`, `public/events`, topic constants, and API packages/routes, e.g., `v1` -> `v2`). Treat published contract schemas as immutable; add a new versioned contract and transition adapter rather than making breaking edits in place.
