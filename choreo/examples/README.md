# eventsalsa/choreo Examples

Runnable examples showing how to attach `eventsalsa.dev/choreo`, `eventsalsa.dev/choreo/trace`, `eventsalsa.dev/choreo/diff`, and `eventsalsa.dev/choreo/viewer` in integration tests without touching application domain logic, persistence schemas, or production bootstrap code.

## Layout

- [`with-event-sourcing/`](./with-event-sourcing/) — Built directly on the `eventsalsa/cqrs` Iteration 5 Ordering + Payments architecture with clean `bootstrap/` DI (zero `choreo` imports in app or `bootstrap/` packages), wiring `choreo.HTTPMiddleware`, `choreo/trace` decorators, and the Watermill trace bridge strictly inside `*_test.go`.
