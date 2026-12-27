---
title: Spectest
description: Test pure Go domain decision and state-evolution rules in memory using Given / When / Then specs with eventsalsa.dev/spectest.
---

`eventsalsa.dev/spectest` provides a zero-dependency BDD `Given / When / Then` test harness for pure Go domain behavior.

It tests your `initial`, `evolve`, and `decide` functions in microseconds using only the Go standard library, with zero dependencies on `eventsalsa.dev/cqrs`, `eventsalsa.dev/store`, databases, or message brokers. Because the exact same pure functions back both Event Sourcing and plain relational state storage in [`eventsalsa.dev/cqrs/persistence`](../cqrs/persistence/), your specification tests stay completely storage-agnostic.

## Installation

Add `eventsalsa.dev/spectest` to your Go module (`Go 1.27.4+` required for Go 1.27 generic methods):

```bash
go get eventsalsa.dev/spectest
```

No migrations, containers, or third-party dependencies are needed.

## How a spec executes

`spectest` operates on three pure domain functions for state type `S` and event type `E`:

- **`initial(streamID string) S`**: builds the starting state for `streamID`.
- **`evolve(state S, event E) S`**: folds a single historical or emitted event into `state`.
- **`decide(state S, cmd C) ([]E, error)`**: evaluates command `cmd` against `state` and returns newly emitted events or a domain error.

When you call `spec.Given(history...).When(streamID, cmd, decide)`:

1. `spectest` validates that `streamID` is non-blank (after `strings.TrimSpace`) and `decide` is non-nil before calling `initial`, `evolve`, or `decide`.
2. `spectest` initializes state by calling `initial(streamID)`.
3. Each event in `Given(...)` is folded in order via `evolve`.
4. `decide(state, cmd)` runs once against the folded state.
5. Only if `decide` returns `err == nil`, each emitted event is folded through `evolve` so `ThenState` inspects the post-command state.
6. An `*Outcome[S, E]` is returned with fluent assertion helpers checking emitted events, post-command state, or returned errors, plus a `t.Cleanup` check ensuring at least one `Then*` assertion ran before the test ends.

:::note
Calling `spec.When(...)` directly without `.Given(...)` starts from `initial(streamID)` with empty history, matching a brand-new stream or record. Returning `(nil, nil)` (or an empty slice) is treated as a valid idempotent no-op decision, verifiable via `ThenNoEvents()` or `Then()`.
:::

## Quick start

Define your events, commands, state, and pure decision functions, then test every rule inside standard `go test` functions:

```go
package domain_test

import (
	"errors"
	"testing"

	"eventsalsa.dev/spectest"
)

var (
	errAlreadyPlaced = errors.New("order already placed")
	errNotPlaced     = errors.New("order not placed")
)

type OrderPlaced struct{ CustomerID string }
type OrderConfirmed struct{}

type PlaceOrder struct{ CustomerID string }
type ConfirmOrder struct{}

type Order struct {
	ID         string
	CustomerID string
	Placed     bool
	Confirmed  bool
}

func initialOrder(id string) Order {
	return Order{ID: id}
}

func evolveOrder(o Order, ev any) Order {
	switch e := ev.(type) {
	case OrderPlaced:
		o.CustomerID = e.CustomerID
		o.Placed = true
	case OrderConfirmed:
		o.Confirmed = true
	}
	return o
}

func decidePlaceOrder(o Order, cmd PlaceOrder) ([]any, error) {
	if o.Placed {
		return nil, errAlreadyPlaced
	}
	return []any{OrderPlaced{CustomerID: cmd.CustomerID}}, nil
}

func decideConfirmOrder(o Order, _ ConfirmOrder) ([]any, error) {
	if !o.Placed {
		return nil, errNotPlaced
	}
	if o.Confirmed {
		return nil, nil // idempotent no-op
	}
	return []any{OrderConfirmed{}}, nil
}

func TestOrderSpecs(t *testing.T) {
	t.Parallel()

	spec := spectest.For(t, initialOrder, evolveOrder)

	// New stream: PlaceOrder emits OrderPlaced and updates state
	spec.When("ord-1", PlaceOrder{CustomerID: "cust-42"}, decidePlaceOrder).
		Then(OrderPlaced{CustomerID: "cust-42"}).
		ThenState(func(o Order) {
			if !o.Placed || o.CustomerID != "cust-42" {
				t.Fatalf("unexpected state: %+v", o)
			}
		})

	// Existing stream: duplicate ConfirmOrder is an idempotent no-op
	spec.Given(
		OrderPlaced{CustomerID: "cust-42"},
		OrderConfirmed{},
	).When("ord-1", ConfirmOrder{}, decideConfirmOrder).
		ThenNoEvents()

	// Empty stream: confirming before placement returns errNotPlaced
	spec.Given().
		When("ord-1", ConfirmOrder{}, decideConfirmOrder).
		ThenErrorIs(errNotPlaced)
}
```

## API and assertion reference

### Harness entrypoints

- **`spectest.For[S, E](t, initial, evolve) *Spec[S, E]`**: creates a specification harness for state type `S` and event type `E` (inferred from `initial` and `evolve`). Panics if `t == nil`; fails immediately via `t.Fatal` if `initial` or `evolve` is `nil`.
- **`spec.Given(events ...E) *GivenSpec[S, E]`**: sets historical events folded before evaluating `When`.
- **`spec.When(streamID, cmd, decide)` / `given.When(streamID, cmd, decide)`**: validates inputs, folds state, and evaluates `decide(state, cmd)`, returning `*Outcome[S, E]`. Fails immediately via `t.Fatal` (before running `initial`, `evolve`, or `decide`, and without registering cleanup) if `streamID` is empty or whitespace-only, or if `decide == nil`. Every returned `*Outcome[S, E]` registers a `t.Cleanup` check that reports an error with the caller's `file:line` if no `Then*` assertion method runs (unless the test has already failed or been skipped).

### Fluent outcome assertions

Every assertion method on `*Outcome[S, E]` marks the outcome as asserted, calls `t.Helper()`, and returns `*Outcome[S, E]` so assertions chain naturally:

| Method | Succeeds when |
| --- | --- |
| `Then(want ...E)` | `err == nil` and emitted events match `want` via `reflect.DeepEqual` (or `len(events) == 0` when `want` is omitted) |
| `ThenNoEvents()` | `err == nil` and no events were emitted (`len(events) == 0`) |
| `ThenState(check func(S))` | `err == nil` (`check` non-nil) and runs custom assertions against post-command `state` |
| `ThenError()` | `err != nil` and `len(events) == 0` (regardless of exact error value) |
| `ThenErrorIs(target error)` | `err != nil`, `len(events) == 0`, and `errors.Is(err, target)` holds |
| `ThenErrorCheck(check func(error))` | `err != nil`, `len(events) == 0` (`check` non-nil), and runs custom error assertions (for example `errors.As` or domain helpers) |

:::tip
Because `Then` compares emitted events using `reflect.DeepEqual`, watch out for non-deterministic fields such as `time.Now()` inside events during specs. Inject a fixed timestamp into the command or check timestamp ranges via custom assertions when needed.
:::

## Subtests and parallel tests

`spectest` holds no shared global state. Inside table-driven or `t.Run` subtests (especially parallel subtests), construct `spectest.For(t, ...)` using the **inner subtest `t`** so failure line numbers and helper calls report against the failing subtest rather than the parent test:

```go
for _, tc := range cases {
	t.Run(tc.name, func(t *testing.T) {
		t.Parallel()
		spec := spectest.For(t, initialOrder, evolveOrder)
		// run tc using inner spec...
	})
}
```

## Pairing with `eventsalsa.dev/cqrs/persistence`

`spectest` shares the exact `Initial`, `Evolve`, and `Decide` function shapes used by `persistence.Decider[S, E]` and `persistence.NewCommandHandler` in [`eventsalsa.dev/cqrs/persistence`](../cqrs/persistence/).

```go
// Domain test (eventsalsa.dev/spectest)
spec := spectest.For(t, domain.InitialOrder, domain.EvolveOrder)
spec.When("ord-1", cmd, domain.DecidePlaceOrder).Then(...)

// Runtime wiring (eventsalsa.dev/cqrs/persistence)
orders := persistence.FromEventRepository(repo, persistence.Decider[domain.Order, any]{
	Initial: domain.InitialOrder,
	Evolve:  domain.EvolveOrder,
})
placeHandler := persistence.MustNewCommandHandler(orders, idOf, domain.DecidePlaceOrder)
```

Whether a service stores streams in [`eventsalsa.dev/store`](../store/) (with or without [`eventsalsa.dev/snapshot`](../snapshot/)) or updates relational tables via `StateRepository[S]`, all domain invariant tests stay pure Go unit tests running in microseconds. Keep PostgreSQL integration tests focused on persistence wiring: ACL translation, `eventmap-gen` codecs, optimistic concurrency retries, inline projections, and snapshots.

:::tip[Complementary runtime trace verification]
`spectest` proves pure domain rules in memory. For end-to-end integration tests, pair it with [`eventsalsa.dev/choreo`](../choreo/) (`choreo/trace` and `choreo verify`) to confirm live cross-context execution traces match your `.choreo` specification.
:::

## Runnable examples

Inspect full domain spec suites paired with `cqrs/persistence` in [`cqrs/examples`](https://github.com/eventsalsa/eventsalsa/tree/main/cqrs/examples):

- [`without-event-sourcing/iteration-3`](https://github.com/eventsalsa/eventsalsa/blob/main/cqrs/examples/without-event-sourcing/iteration-3/internal/domain/decider_test.go): `spectest` specs over a pure `Decider` backed by relational `StateRepository`.
- [`with-event-sourcing/iteration-3`](https://github.com/eventsalsa/eventsalsa/blob/main/cqrs/examples/with-event-sourcing/iteration-3/internal/domain/decider_test.go): `spectest` specs over an event-sourced `Order` `Decider`.
- [`with-event-sourcing/iteration-4`](https://github.com/eventsalsa/eventsalsa/blob/main/cqrs/examples/with-event-sourcing/iteration-4/internal/domain/decider_test.go): Extends specs with `AddOrderItem`, multi-event state assertions (`ThenState`), and `domain.IsRejection` checks.
