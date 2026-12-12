---
name: eventsalsa-domain
description: Write pure functional Go deciders (Initial, Evolve, Decide), sentinel errors, domain policies, and eventsalsa.dev/spectest unit suites.
---

# Pure Go Domain Modeling & `eventsalsa.dev/spectest`

Keep every aggregate and policy free of databases, serialization tags for transport, and infrastructure interfaces.

## Functional Decider Pattern

```go
package domain

import "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/ordering/domain/events"

type Order struct {
	ID         string
	CustomerID string
	Status     string
	TotalCents int64
	Version    int64
}

func InitialOrder() Order {
	return Order{}
}

func EvolveOrder(state Order, ev any) Order {
	switch e := ev.(type) {
	case events.OrderCreated:
		state.ID = state.ID
		state.CustomerID = e.CustomerID
		state.Status = StatusDraft
	case *events.OrderCreated:
		state.CustomerID = e.CustomerID
		state.Status = StatusDraft
	}
	state.Version++
	return state
}

func DecideCreateOrder(state Order, cmd CreateOrder) ([]any, error) {
	if state.Status != "" {
		return nil, ErrAlreadyCreated
	}
	return []any{events.OrderCreated{CustomerID: cmd.CustomerID}}, nil
}
```

## Rules for Domain Packages

1. **Zero non-stdlib imports** (except sibling `domain/events` and `eventsalsa.dev/spectest` inside `*_test.go`).
2. **Domain rejections are sentinel errors** (`var ErrAlreadyCreated = errors.New(...)`)—classify them at `bootstrap` command bus middleware, not via domain methods.
3. **Policies in `domain/` translate local domain facts** into local commands without touching message brokers or integration schemas directly; `infra/subscribers` act as Inbound ACLs converting `public/events` to domain facts.

## Testing with `eventsalsa.dev/spectest`

Test every command invariant and rejection path in microseconds with zero DB containers:

```go
spec := spectest.For(t, domain.InitialOrder, domain.EvolveOrder)

spec.When("ord-1", domain.CreateOrder{OrderID: "ord-1", CustomerID: "cust-1"}, domain.DecideCreateOrder).
	Then(events.OrderCreated{CustomerID: "cust-1"})

spec.Given("ord-1", events.OrderCreated{CustomerID: "cust-1"}).
	When("ord-1", domain.CreateOrder{OrderID: "ord-1", CustomerID: "cust-1"}, domain.DecideCreateOrder).
	ThenErr(domain.ErrAlreadyCreated)
```
