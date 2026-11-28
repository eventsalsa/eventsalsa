# eventsalsa/spectest

[![CI](https://github.com/eventsalsa/eventsalsa/actions/workflows/ci.yml/badge.svg)](https://github.com/eventsalsa/eventsalsa/actions/workflows/ci.yml)
[![Go Report Card](https://goreportcard.com/badge/eventsalsa.dev/spectest)](https://goreportcard.com/report/eventsalsa.dev/spectest)
[![GoDoc](https://pkg.go.dev/badge/eventsalsa.dev/spectest.svg)](https://pkg.go.dev/eventsalsa.dev/spectest)

`eventsalsa.dev/spectest` provides a zero-database, sub-millisecond BDD `Given / When / Then` specification harness for testing pure Go decision (`decide`) and state-evolution (`initial`, `evolve`) functions in Go 1.27+.

It relies strictly on the Go standard library (`errors`, `reflect`, `testing`)—with zero dependencies on `eventsalsa/cqrs`, `eventsalsa/store`, databases, or brokers—so domain unit tests remain fast and persistence-agnostic whether backed by Event Sourcing or relational state tables.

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

## Assertions

- `Then(want ...E)` — asserts `When` succeeded and emitted the exact events in `want` (or zero events when empty).
- `ThenNoEvents()` — asserts `When` succeeded without emitting any events.
- `ThenState(check func(state S))` — asserts `When` succeeded and runs assertions against the folded post-command state.
- `ThenError()` — asserts `When` returned a non-nil error.
- `ThenErrorIs(target error)` — asserts the returned error matches `target` via `errors.Is`.
- `ThenErrorCheck(check func(err error))` — asserts a non-nil error and passes it to `check`.

## Development

```bash
make check
```
