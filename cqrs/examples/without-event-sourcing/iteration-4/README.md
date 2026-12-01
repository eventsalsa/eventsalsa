# Iteration 4 — Async Command Dispatch & Poison DLQ via Watermill

In Iteration 4 of `without-event-sourcing`, the domain model (`internal/domain`), `eventsalsa.dev/cqrs/persistence` `Decider`/`StateRepository`, ACLs, and read queries stay **identical** to [`../iteration-3/`](../iteration-3/). Only the write transport switches from synchronous in-process `command.Bus.Dispatch` to asynchronous dispatch over **ThreeDotsLabs Watermill**.

## What Iteration 4 Demonstrates

- **Symmetric `command.Bus` ingress (`bootstrap.go`):** Callers keep dispatching `&commands.PlaceOrder` / `&commands.CancelOrder` onto an edge `command.Bus`, while an internal async worker `command.Bus` executes the `Decider` behind Watermill topics (`commands.orders.place`, `commands.orders.cancel`).
- **`cqrs.Observability` preservation (`internal/infra/messaging/metadata.go`):**
  - `CommandToMessage` copies `TraceID` and promotes the active `obs.CommandID` (or `obs.CausationID`) into `eventsalsa_causation_id`.
  - `ContextWithMessageObservability` restores `TraceID` and `CausationID` while deliberately leaving `CommandID` empty so the worker bus's `command.ObservabilityMiddleware` mints its own execution `CommandID` without corrupting causal lineage.
- **`command.IsRejected` vs `middleware.Retry` + `PoisonQueueWithFilter` (`internal/infra/messaging/transport.go`):**
  - The worker `command.Bus` sets `command.WithPassthroughErrors()` so classified domain rejections (`command.Reject`) reach Watermill rather than returning `nil` and being silently `Ack`ed.
  - `middleware.Retry.ShouldRetry` skips retries immediately for `command.IsRejected(err)`, `acl.ErrEmptyCommand`, and corrupt payloads, forwarding them straight to `commands.orders.poison` while still retrying transient infrastructure outages up to `MaxRetries`.

## Run

```bash
go run ./without-event-sourcing/iteration-4
go test -race -count=1 ./without-event-sourcing/iteration-4/...
```
