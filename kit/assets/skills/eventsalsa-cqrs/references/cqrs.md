# CQRS, `Decider`, `spectest` & Bus Pipeline Reference

## Pure `Decider[S, E]` & `spectest`

```go
package domain

import "errors"

var (
	ErrAlreadyPlaced = errors.New("order: already placed")
	ErrEmptyOrder    = errors.New("order: empty")
)

type Order struct {
	ID         string
	Status     string
	TotalCents int64
}

type PlaceOrder struct{ OrderID string }

func InitialOrder(id string) Order { return Order{ID: id} }

func EvolveOrder(s Order, ev any) Order {
	switch ev.(type) {
	case OrderPlaced:
		s.Status = "placed"
	}
	return s
}

func DecidePlaceOrder(s Order, _ PlaceOrder) ([]any, error) {
	if s.Status == "placed" {
		return nil, ErrAlreadyPlaced
	}
	if s.TotalCents <= 0 {
		return nil, ErrEmptyOrder
	}
	return []any{OrderPlaced{OrderID: s.ID, TotalCents: s.TotalCents}}, nil
}
```

```go
spec := spectest.For(t, domain.InitialOrder, domain.EvolveOrder)

spec.Given(domain.OrderCreated{OrderID: "ord-1"}).
	When("ord-1", domain.PlaceOrder{OrderID: "ord-1"}, domain.DecidePlaceOrder).
	ThenErrorIs(domain.ErrEmptyOrder)
```

Every `Outcome` returned by `When` requires at least one `Then*` assertion (`Then`, `ThenNoEvents`, `ThenErrorIs`, `ThenError`, `ThenErrorCheck`, `ThenState`).

## Canonical `command.Bus` & `query.Bus` Pipelines

```go
func newCommandBus(
	classify func(error) error,
	isRetryable func(error) bool,
	inner ...command.Middleware,
) (*command.Bus, error) {
	obsMW, err := command.ObservabilityMiddleware()
	if err != nil {
		return nil, err
	}
	classifyMW, err := command.ErrorClassifierMiddleware(func(err error) error {
		if mapped := classify(err); mapped != nil {
			return mapped
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	retryMW, err := command.RetryMiddleware(command.RetryConfig{
		MaxAttempts: 3,
		BaseBackoff: 5 * time.Millisecond,
		MaxBackoff:  25 * time.Millisecond,
		RetryIf:     isRetryable, // e.g., cqrspostgres.IsConcurrencyConflict (never rejections)
	})
	if err != nil {
		return nil, err
	}
	mws := []command.Middleware{
		obsMW,
		command.DisallowNestedCommandMiddleware(),
	}
	for _, mw := range inner {
		if mw != nil {
			mws = append(mws, mw)
		}
	}
	mws = append(mws, classifyMW, retryMW)
	return command.NewBus(command.WithMiddleware(mws...))
}

func newQueryBus() (*query.Bus, error) {
	obsMW, err := query.ObservabilityMiddleware()
	if err != nil {
		return nil, err
	}
	return query.NewBus(query.WithMiddleware(obsMW, query.DisallowInCommandMiddleware()))
}
```

## Restoring Causation on Inbound Command Dispatch

```go
ctx = cqrs.WithObservability(ctx, cqrs.Observability{
	TraceID:     meta[messaging.MetaTraceID],
	CausationID: meta[messaging.MetaEventID],
	// Leave CommandID empty so ObservabilityMiddleware generates a fresh CommandID.
})
err := cmdBus.Dispatch(ctx, cmd)
```
