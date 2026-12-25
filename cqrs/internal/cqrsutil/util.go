// Package cqrsutil provides shared internal reflection, middleware-chaining, and
// ID-generation helpers for the eventsalsa.dev/cqrs module.
package cqrsutil

import (
	"context"
	"fmt"
	"reflect"
	"strings"
)

// Chain composes middlewares in outermost-first execution order, returning nilErr
// if any entry is nil.
func Chain[M ~func(F) F, F any](nilErr error, mws ...M) (M, error) {
	for i, mw := range mws {
		if mw == nil {
			return nil, fmt.Errorf("%w: index %d", nilErr, i)
		}
	}
	copied := make([]M, len(mws))
	copy(copied, mws)
	return func(next F) F {
		wrapped := next
		for i := len(copied) - 1; i >= 0; i-- {
			wrapped = copied[i](wrapped)
		}
		return wrapped
	}, nil
}

// ConcreteMessageType validates that T is not an interface type, returning invalidErr otherwise.
func ConcreteMessageType[T any](invalidErr error) (reflect.Type, error) {
	rt := reflect.TypeFor[T]()
	if rt.Kind() == reflect.Interface {
		return nil, invalidErr
	}
	return rt, nil
}

func isNillableKind(kind reflect.Kind) bool {
	switch kind {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return true
	default:
		return false
	}
}

// IsNilValue reports whether v is nil or a typed-nil value of a nillable kind.
func IsNilValue(v any) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	return isNillableKind(rv.Kind()) && rv.IsNil()
}

// IsNilMessage reports whether v is nil or a typed-nil interface/pointer value.
func IsNilMessage(v any) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Interface, reflect.Pointer:
		return rv.IsNil()
	default:
		return false
	}
}

// NewIDGenerator validates fn against nilErr and returns a generator that rejects
// empty or whitespace-only IDs with emptyErr.
func NewIDGenerator(fn func() string, nilErr, emptyErr error) (func() (string, error), error) {
	if fn == nil {
		return nil, nilErr
	}
	return func() (string, error) {
		id := fn()
		if strings.TrimSpace(id) == "" {
			return "", emptyErr
		}
		return id, nil
	}, nil
}

// ConvertResult converts raw middleware/handler output into R, accepting untyped nil
// only for nillable result types R, and otherwise wraps mismatchErr.
func ConvertResult[R any](raw any, mismatchErr error) (R, error) {
	var zero R
	if raw == nil && isNillableKind(reflect.TypeFor[R]().Kind()) {
		return zero, nil
	}
	typed, ok := raw.(R)
	if !ok {
		return zero, fmt.Errorf("%w: got %T, want %T", mismatchErr, raw, zero)
	}
	return typed, nil
}

type commandScopeKey struct{}

type commandScope struct {
	nested bool
}

// EnterCommandScope marks ctx as executing inside a command boundary while recording whether
// ctx was already inside an enclosing command scope. Callers must pass a non-nil ctx.
func EnterCommandScope(ctx context.Context) context.Context {
	return context.WithValue(ctx, commandScopeKey{}, commandScope{
		nested: InCommandScope(ctx),
	})
}

// InCommandScope reports whether ctx is currently executing inside a command scope.
func InCommandScope(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	_, ok := ctx.Value(commandScopeKey{}).(commandScope)
	return ok
}

// IsNestedCommandScope reports whether the active command scope entered an enclosing
// command scope.
func IsNestedCommandScope(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	scope, ok := ctx.Value(commandScopeKey{}).(commandScope)
	return ok && scope.nested
}
