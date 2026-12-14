---
name: eventsalsa-domain
description: Write pure functional Go deciders (Initial, Evolve, Decide), directory-versioned domain events (v1/v2), sentinel errors, domain policies, and eventsalsa.dev/spectest unit suites.
---

# Pure Go Domain Modeling & `eventsalsa.dev/spectest`

Keep every aggregate, event, and policy free of databases, transport frameworks, and infrastructure interfaces.

## File Granularity (Anti-Stacking)

- **`internal/<mod>/domain/events/v<N>/<event_snake_case>.go`**: Place ONE event struct per file inside versioned packages (`package v1`, `package v2`, ...) with explicit `json:"snake_case"` struct tags.
  - Reuse the **canonical struct name** across versions (`v1.OrderPlaced` -> `v2.OrderPlaced`); never suffix struct names with `V2`.
  - Keep released `v1` structs immutable; introduce new schemas in `v2/<event>.go`.
- **`internal/<mod>/domain/<aggregate>.go`**: State struct, status constants, `Initial*(streamID string) State`, and `Evolve*(state State, ev any) State` (handling only the latest `vN` struct for evolved events).
- **`internal/<mod>/domain/errors.go`**: Plain `errors.New(...)` sentinel errors.
- **`internal/<mod>/domain/<command_snake_case>.go`**: One command struct + `Decide*` function per file.
- **`internal/<mod>/domain/<policy_snake_case>.go`**: One pure domain policy per file.

## Functional Decider Pattern

```go
package domain

import eventsv1 "example.com/service/internal/ordering/domain/events/v1"

type Order struct {
	ID         string
	CustomerID string
	Status     string
	Version    int64
}

func InitialOrder(streamID string) Order {
	return Order{ID: streamID}
}

func EvolveOrder(state Order, ev any) Order {
	switch e := ev.(type) {
	case eventsv1.OrderCreated:
		state.CustomerID = e.CustomerID
		state.Status = StatusDraft
	case *eventsv1.OrderCreated:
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
	return []any{eventsv1.OrderCreated{CustomerID: cmd.CustomerID}}, nil
}
```

## Rules for Domain Packages

1. **Zero non-stdlib imports** (except sibling `domain/events/...` and `eventsalsa.dev/spectest` inside `*_test.go`).
2. **Domain rejections are sentinel errors** (`var ErrAlreadyCreated = errors.New(...)`)—classify them in `bootstrap/rejections.go` bus middleware, never via domain methods.
3. **Policies in `domain/` translate local notices** into local commands without touching message brokers or integration schemas directly; `infra/subscribers` act as stateless Inbound ACLs converting `public/events` to domain notices into `command.Bus`.
4. **No generic shared-kernel `Principal` or system actor:** Domain types stay unaware of transport credentials. If an invariant or emitted domain event requires caller identity, `infra/cqrs/` maps it explicitly from `context.Context` into a domain-specific field on the command/event. Keep multi-actor `.choreo` commands unified only when intention, invariants, and emitted events are identical across roles.
5. **Immutable versioned event schemas (`forge check-events`):** Run `forge check-events -dir . -against main` before finishing event changes (`EVENT001`–`EVENT005`). Never delete, rename, or mutate committed `v1`/`vN` structs or their JSON wire keys/types; introduce `events/v(N+1)/<event>.go` with an upcaster and keep `.choreo` `event` declarations in parity.
6. **Self-contained domain events:** Fold cross-command attributes needed by projections or outbound integration contracts into aggregate state (`Evolve*`) and emit them on the domain event (`Decide*`) so downstream consumers remain pure derivations of the event stream.

## Testing with `eventsalsa.dev/spectest`

Test every command invariant and rejection path in microseconds with zero DB containers (`Initial*` takes `streamID string`, `Given(events...)` takes historical events without `streamID`, `When(streamID, cmd, decide)` folds history from `Initial(streamID)`, and `ThenErrorIs` checks sentinel errors):

```go
spec := spectest.For(t, domain.InitialOrder, domain.EvolveOrder)

spec.When("ord-1", domain.CreateOrder{OrderID: "ord-1", CustomerID: "cust-1"}, domain.DecideCreateOrder).
	Then(eventsv1.OrderCreated{CustomerID: "cust-1"})

spec.Given(eventsv1.OrderCreated{CustomerID: "cust-1"}).
	When("ord-1", domain.CreateOrder{OrderID: "ord-1", CustomerID: "cust-1"}, domain.DecideCreateOrder).
	ThenErrorIs(domain.ErrAlreadyCreated)
```
