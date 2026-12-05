# eventsalsa/choreo Examples

Runnable examples showing how to attach `eventsalsa.dev/choreo`, `eventsalsa.dev/choreo/trace`, `eventsalsa.dev/choreo/diff`, and `eventsalsa.dev/choreo/viewer` at test or bootstrap boundaries without changing application domain logic or persistence schemas.

## Layout

- [`with-event-sourcing/`](./with-event-sourcing/) — Built directly on the `eventsalsa/cqrs` Iteration 5 Ordering + Payments architecture, adding an HTTP mux edge (`choreo.HTTPMiddleware`), `choreo/trace` decorators (`CommandMiddleware`, `WrapEventStore`, `WrapInlineProjection`, `WrapReactor(..., WithReactorAsRelay())`), and a lightweight ~35-line Watermill bridge in `bootstrap/choreo.go`.
