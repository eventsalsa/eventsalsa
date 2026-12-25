package cqrsutil_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"eventsalsa.dev/cqrs/internal/cqrsutil"
)

func assertConvertNilRejected[R any](t *testing.T, errMismatch error) {
	t.Helper()

	if _, err := cqrsutil.ConvertResult[R](nil, errMismatch); !errors.Is(err, errMismatch) {
		var zero R
		t.Fatalf("ConvertResult[%T](nil) got err=%v, want %v", zero, err, errMismatch)
	}
}

func assertConvertNilAccepted[R any](t *testing.T, errMismatch error, isNil func(R) bool) {
	t.Helper()

	got, err := cqrsutil.ConvertResult[R](nil, errMismatch)
	if err != nil {
		t.Fatalf("ConvertResult[%T](nil) unexpected err=%v", got, err)
	}
	if !isNil(got) {
		t.Fatalf("ConvertResult[%T](nil) got %#v, want nil", got, got)
	}
}

func TestConvertResult_UntypedNil(t *testing.T) {
	t.Parallel()

	errMismatch := errors.New("result type mismatch")

	t.Run("non-nillable int", func(t *testing.T) {
		t.Parallel()
		assertConvertNilRejected[int](t, errMismatch)
	})
	t.Run("non-nillable string", func(t *testing.T) {
		t.Parallel()
		assertConvertNilRejected[string](t, errMismatch)
	})
	t.Run("non-nillable struct", func(t *testing.T) {
		t.Parallel()
		assertConvertNilRejected[struct{}](t, errMismatch)
	})

	t.Run("nillable pointer", func(t *testing.T) {
		t.Parallel()
		assertConvertNilAccepted[*struct{}](t, errMismatch, func(v *struct{}) bool { return v == nil })
	})
	t.Run("nillable slice", func(t *testing.T) {
		t.Parallel()
		assertConvertNilAccepted[[]string](t, errMismatch, func(v []string) bool { return v == nil })
	})
	t.Run("nillable map", func(t *testing.T) {
		t.Parallel()
		assertConvertNilAccepted[map[string]int](t, errMismatch, func(v map[string]int) bool { return v == nil })
	})
	t.Run("nillable func", func(t *testing.T) {
		t.Parallel()
		assertConvertNilAccepted[func()](t, errMismatch, func(v func()) bool { return v == nil })
	})
	t.Run("nillable chan", func(t *testing.T) {
		t.Parallel()
		assertConvertNilAccepted[chan int](t, errMismatch, func(v chan int) bool { return v == nil })
	})
	t.Run("nillable any", func(t *testing.T) {
		t.Parallel()
		assertConvertNilAccepted[any](t, errMismatch, func(v any) bool { return v == nil })
	})
}

func TestChain_OrderCopyAndNilRejection(t *testing.T) {
	t.Parallel()

	errNilMW := errors.New("nil middleware")
	type fn func() []string
	type mw func(fn) fn

	makeMW := func(name string) mw {
		return func(next fn) fn {
			return func() []string {
				return append([]string{name}, next()...)
			}
		}
	}

	// Empty chain acts as identity.
	empty, err := cqrsutil.Chain[mw](errNilMW)
	if err != nil {
		t.Fatalf("empty Chain: %v", err)
	}
	if got := empty(func() []string { return []string{"base"} })(); !slices.Equal(got, []string{"base"}) {
		t.Fatalf("empty Chain got %v, want [base]", got)
	}

	// Outermost-first order and slice copy isolation.
	mws := []mw{makeMW("outer"), makeMW("inner")}
	chain, err := cqrsutil.Chain[mw](errNilMW, mws...)
	if err != nil {
		t.Fatalf("Chain: %v", err)
	}
	mws[1] = makeMW("mutated")
	if got := chain(func() []string { return []string{"handler"} })(); !slices.Equal(got, []string{"outer", "inner", "handler"}) {
		t.Fatalf("Chain got %v, want [outer inner handler]", got)
	}

	// Nil entries rejected with nilErr and index.
	if _, err := cqrsutil.Chain[mw](errNilMW, nil); !errors.Is(err, errNilMW) || !strings.Contains(err.Error(), "index 0") {
		t.Fatalf("Chain(nil) err = %v, want errNilMW at index 0", err)
	}
	if _, err := cqrsutil.Chain[mw](errNilMW, makeMW("outer"), nil); !errors.Is(err, errNilMW) || !strings.Contains(err.Error(), "index 1") {
		t.Fatalf("Chain(outer, nil) err = %v, want errNilMW at index 1", err)
	}
}

func TestCommandScope(t *testing.T) {
	t.Parallel()

	// Readers remain nil-safe.
	if cqrsutil.InCommandScope(nil) { //nolint:staticcheck // SA1012: verifying nil-safe reader
		t.Fatal("InCommandScope(nil) = true, want false")
	}
	if cqrsutil.IsNestedCommandScope(nil) { //nolint:staticcheck // SA1012: verifying nil-safe reader
		t.Fatal("IsNestedCommandScope(nil) = true, want false")
	}

	// EnterCommandScope panics loudly on nil ctx.
	t.Run("EnterCommandScope panics on nil ctx", func(t *testing.T) {
		t.Parallel()

		defer func() {
			if recover() == nil {
				t.Fatal("expected EnterCommandScope(nil) to panic")
			}
		}()
		_ = cqrsutil.EnterCommandScope(nil) //nolint:staticcheck // SA1012: verifying strict non-nil ctx panic
	})

	outer := cqrsutil.EnterCommandScope(context.Background())
	if !cqrsutil.InCommandScope(outer) || cqrsutil.IsNestedCommandScope(outer) {
		t.Fatalf("outer scope: in=%v nested=%v, want true/false", cqrsutil.InCommandScope(outer), cqrsutil.IsNestedCommandScope(outer))
	}

	nested := cqrsutil.EnterCommandScope(outer)
	if !cqrsutil.InCommandScope(nested) || !cqrsutil.IsNestedCommandScope(nested) {
		t.Fatalf("nested scope: in=%v nested=%v, want true/true", cqrsutil.InCommandScope(nested), cqrsutil.IsNestedCommandScope(nested))
	}
}
