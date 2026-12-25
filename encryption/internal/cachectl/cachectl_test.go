package cachectl

import (
	"bytes"
	"context"
	"testing"
)

func TestWithDeferredPut_NilPanics(t *testing.T) {
	t.Parallel()

	defer func() {
		r := recover()
		if r == nil {
			t.Fatal("expected panic for nil PendingPut")
		}
		if got, want := r, "cachectl: pending put cannot be nil"; got != want {
			t.Fatalf("panic = %v, want %q", got, want)
		}
	}()

	_ = WithDeferredPut(context.Background(), nil)
}

func TestDeferredPutFromContext_Absent(t *testing.T) {
	t.Parallel()

	got, ok := DeferredPutFromContext(context.Background())
	if ok || got != nil {
		t.Fatalf("DeferredPutFromContext = (%v, %v), want (nil, false)", got, ok)
	}
}

func TestDeferredPut_Lifecycle(t *testing.T) {
	t.Parallel()

	var pending PendingPut
	ctx := WithDeferredPut(context.Background(), &pending)

	got, ok := DeferredPutFromContext(ctx)
	if !ok {
		t.Fatal("expected PendingPut in context")
	}
	if got != &pending {
		t.Fatal("retrieved PendingPut does not match attached instance")
	}

	var calls []int
	wantDEK := []byte("0123456789abcdef0123456789abcdef")

	got.Add(func(dek []byte) {
		if !bytes.Equal(dek, wantDEK) {
			t.Errorf("callback 1 dek = %x, want %x", dek, wantDEK)
		}
		calls = append(calls, 1)
	})
	got.Add(func(dek []byte) {
		if !bytes.Equal(dek, wantDEK) {
			t.Errorf("callback 2 dek = %x, want %x", dek, wantDEK)
		}
		calls = append(calls, 2)
	})

	if len(calls) != 0 {
		t.Fatalf("callbacks ran before Commit: %v", calls)
	}

	pending.Commit(wantDEK)
	if len(calls) != 2 || calls[0] != 1 || calls[1] != 2 {
		t.Fatalf("calls = %v, want [1 2]", calls)
	}

	// Second Commit must be a no-op because Commit clears pending callbacks.
	pending.Commit(wantDEK)
	if len(calls) != 2 {
		t.Fatalf("callbacks ran on second Commit: %v", calls)
	}
}
