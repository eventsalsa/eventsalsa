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

## Dual-Entry Command Handlers (`infra/commands/` & `infra/public/`)

When both external delivery edges (`*commandsv1.Foo`) and intra-BC policy reactors (`domain.Foo`) dispatch the same command, keep the domain handler in `<ctx>/infra/commands/` as the core and register a versioned public-contract handler in `<ctx>/infra/public/commands/v1/` alongside it on `command.Bus` (no redundant `V1` suffix on handler struct names; reserve `ACL` for cross-BC `subscribers/` and external `gateways/`).

```go
// <ctx>/infra/commands/foo.go
package commands

// Core domain handler: intra-BC reactors dispatch domain.Foo directly.
type FooHandler struct {
	// aggregate store / dependencies
}

var _ command.Handler[domain.Foo] = (*FooHandler)(nil)

func (h *FooHandler) Handle(ctx context.Context, cmd domain.Foo) error {
	// load aggregate, run domain decision, persist events
	return nil
}
```

```go
// <ctx>/infra/public/commands/v1/foo.go
package v1

var (
	ErrInvalidFooContract   = errors.New("foo: invalid public contract")
	ErrInvalidSealedPayload = errors.New("foo: invalid sealed payload")
)

// Public-contract handler: delivery edges dispatch *commandsv1.Foo strictly through public/.
// Single-entry external-only commands may handle directly here without a domain wrapper.
type FooHandler struct {
	inner command.Handler[domain.Foo]
	open  func(ctx context.Context, sealed *commandsv1.SealedPayload) (FooSecret, error)
}

var _ command.Handler[*commandsv1.Foo] = (*FooHandler)(nil)

func (h *FooHandler) Handle(ctx context.Context, msg *commandsv1.Foo) error {
	domainCmd, err := h.translate(ctx, msg)
	if err != nil {
		return err
	}
	// Call directly inside the same command scope (avoids ErrNestedCommand and
	// double retries). Because RetryMiddleware wraps this handler, transient
	// retries on h.inner.Handle re-enter Handle: keep translation idempotent and
	// cache unwrapped payloads or keyring lookups if open hits a KMS.
	return h.inner.Handle(ctx, domainCmd)
}

func (h *FooHandler) translate(ctx context.Context, msg *commandsv1.Foo) (domain.Foo, error) {
	if msg == nil || msg.Id == "" {
		return domain.Foo{}, command.Reject(ErrInvalidFooContract)
	}
	secret, err := h.open(ctx, msg.Secret)
	if err != nil {
		// Classify deterministic unsealing failures as permanent refusals so
		// RetryMiddleware never retries them; leave transient/context errors raw.
		if errors.Is(err, ErrInvalidSealedPayload) {
			return domain.Foo{}, command.Reject(err)
		}
		return domain.Foo{}, err
	}
	return domain.Foo{ID: msg.Id, Secret: secret.Value}, nil
}
```

```go
// Alias <ctx>/infra/public/commands/v1 as commandshandlersv1 when imported beside commands.
func registerFoo(
	cmdBus *command.Bus,
	domainHandler *commands.FooHandler,
	publicHandler *commandshandlersv1.FooHandler,
) error {
	if err := command.Register(cmdBus, domainHandler); err != nil { // domain.Foo (intra-BC)
		return err
	}
	return command.Register(cmdBus, publicHandler) // *commandsv1.Foo (delivery edge)
}
```

Versioned read handlers mirror `<ctx>/public/queries/vN/` the same way: `<ctx>/infra/public/queries/v1/get_foo.go` defines `package v1` `type GetFooHandler struct` implementing `query.Handler[*queriesv1.GetFoo, *queriesv1.GetFooResult]`. Shared `ErrorClassifierMiddleware` mapping lives in `<ctx>/infra/commands/errors.go`; outbound event-to-contract publishing stays in `reactors/` / `messaging/`.
