# eventsalsa/choreo Examples

Runnable examples showing how to attach `eventsalsa.dev/choreo`, `eventsalsa.dev/choreo/trace`, `eventsalsa.dev/choreo/diff`, and `eventsalsa.dev/choreo/viewer` in integration tests without touching application domain logic, persistence schemas, or production bootstrap code.

## Layout

- [`with-event-sourcing/`](./with-event-sourcing/) — Built directly on the `eventsalsa/cqrs` Iteration 5 Ordering + Payments architecture with clean `bootstrap/` DI (zero `choreo` imports in `internal/`, `bootstrap/`, `http/`, or `cmd/app/`), wiring `choreo/trace` decorators and broker trace propagation strictly inside [`integration_test/`](./with-event-sourcing/integration_test/).
