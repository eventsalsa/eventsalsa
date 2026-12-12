# eventsalsa/choreo Examples

Runnable examples showing how to attach `eventsalsa.dev/choreo` and `eventsalsa.dev/choreo/trace` in integration tests to emit choreography traces without touching application domain logic, persistence schemas, or production bootstrap code, then render interactive maps and PR diffs using the `choreo` CLI (`eventsalsa.dev/choreo/cmd/choreo`).

## Layout

- [`with-event-sourcing/`](./with-event-sourcing/) — Built directly on the `eventsalsa/cqrs` Iteration 5 Ordering + Payments architecture with clean `bootstrap/` DI (zero `choreo` imports in `internal/`, `bootstrap/`, `http/`, or `cmd/app/`), wiring `choreo/trace` decorators and broker trace propagation strictly inside [`integration_test/`](./with-event-sourcing/integration_test/).
