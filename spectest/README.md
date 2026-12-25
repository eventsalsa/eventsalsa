# eventsalsa/spectest

[![CI](https://github.com/eventsalsa/eventsalsa/actions/workflows/ci.yml/badge.svg)](https://github.com/eventsalsa/eventsalsa/actions/workflows/ci.yml)
[![GoDoc](https://pkg.go.dev/badge/eventsalsa.dev/spectest.svg)](https://pkg.go.dev/eventsalsa.dev/spectest)

`eventsalsa.dev/spectest` provides a zero-database, sub-millisecond BDD `Given / When / Then` specification harness for testing pure Go decision (`decide`) and state-evolution (`initial`, `evolve`) functions in Go 1.27+.

It relies strictly on the Go standard library—with zero dependencies on `eventsalsa/cqrs`, `eventsalsa/store`, databases, or brokers—so domain unit tests remain fast and persistence-agnostic whether backed by Event Sourcing or relational state tables.

## Installation

```bash
go get eventsalsa.dev/spectest
```

Requires Go `1.27.4+`.

## Quick Start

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

	spec.When("ord-1", PlaceOrder{CustomerID: "cust-42"}, decidePlaceOrder).
		Then(OrderPlaced{CustomerID: "cust-42"}).
		ThenState(func(o Order) {
			if !o.Placed || o.CustomerID != "cust-42" {
				t.Fatalf("unexpected state: %+v", o)
			}
		})

	spec.Given(
		OrderPlaced{CustomerID: "cust-42"},
		OrderConfirmed{},
	).When("ord-1", ConfirmOrder{}, decideConfirmOrder).
		ThenNoEvents()

	spec.Given().
		When("ord-1", ConfirmOrder{}, decideConfirmOrder).
		ThenErrorIs(errNotPlaced)
}
```

## Assertions & Guards

- `When(streamID, cmd, decide)` fails immediately via `t.Fatal` if `streamID` is empty or whitespace-only, or if `decide` is `nil`.
- Every `Outcome` returned by `When` registers a `t.Cleanup` check that fails the test with the caller's `file:line` if no `Then*` assertion method runs (unless the test has already failed or been skipped).
- `Then(want ...E)` — asserts `When` succeeded and emitted the exact events in `want` (or zero events when empty).
- `ThenNoEvents()` — asserts `When` succeeded without emitting any events.
- `ThenState(check func(state S))` — asserts `When` succeeded and runs assertions against the folded post-command state.
- `ThenError()` — asserts `When` returned a non-nil error and emitted no events (`len(events) == 0`).
- `ThenErrorIs(target error)` — asserts `When` returned an error matching `target` via `errors.Is` and emitted no events (`len(events) == 0`).
- `ThenErrorCheck(check func(err error))` — asserts `When` returned a non-nil error, emitted no events (`len(events) == 0`), and passes the error to `check`.

## Development

```bash
make check
```
