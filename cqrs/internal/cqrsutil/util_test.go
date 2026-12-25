package cqrsutil_test

import (
	"errors"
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
