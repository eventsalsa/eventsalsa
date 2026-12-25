package trace

import (
	"errors"
	"strings"
	"sync"
	"testing"

	"eventsalsa.dev/choreo"
)

func TestTxTraceBuffer_SettledErrorsAndIdempotentDiscard(t *testing.T) {
	t.Parallel()

	t.Run("Recorder.RecordError handles nil receiver and nil error", func(t *testing.T) {
		t.Parallel()
		var nilRec *choreo.Recorder
		nilRec.RecordError(errors.New("ignored"))

		rec, err := choreo.NewRecorder()
		if err != nil {
			t.Fatalf("NewRecorder: %v", err)
		}
		rec.RecordError(nil)
		if _, err := rec.Compile(); err != nil {
			t.Fatalf("Compile after nil error: %v", err)
		}
		rec.RecordError(errors.New("boom"))
		if _, err := rec.Compile(); err == nil || !strings.Contains(err.Error(), "boom") {
			t.Fatalf("Compile error = %v, want boom", err)
		}
	})

	t.Run("settled buffer reports errors without deadlocking", func(t *testing.T) {
		t.Parallel()
		rec, err := choreo.NewRecorder()
		if err != nil {
			t.Fatalf("NewRecorder: %v", err)
		}
		buf := newTxTraceBuffer(rec, nil)
		buf.flush()
		// Repeated discard after settle/commit stays idempotent.
		buf.discard()
		if _, err := rec.Compile(); err != nil {
			t.Fatalf("discard after flush must stay idempotent, got %v", err)
		}

		state := choreo.TraceState{TraceID: "t1", CurrentStepID: "s1"}
		buf.recordStep("orders", state, &choreo.Step{Kind: choreo.KindCommand, Name: "PlaceOrder"})
		buf.bindTraceState("k1", state)
		buf.bindTraceStateIfAbsent("k2", state)
		buf.flush()

		child := buf.child()
		child.flushToParent(buf, []txTraceOp{{bindState: &txBindStateOp{key: "k3", state: state}}})

		_, compErr := rec.Compile()
		if compErr == nil {
			t.Fatal("expected Compile to surface errors from settled txTraceBuffer calls")
		}
		for _, want := range []string{"recordStep", "bindTraceState", "bindTraceStateIfAbsent", "flush called on settled", "flushToParent"} {
			if !strings.Contains(compErr.Error(), want) {
				t.Fatalf("Compile error %q missing %q", compErr.Error(), want)
			}
		}
	})

	t.Run("concurrent settled mutations remain race-free", func(t *testing.T) {
		t.Parallel()
		rec, err := choreo.NewRecorder()
		if err != nil {
			t.Fatalf("NewRecorder: %v", err)
		}
		buf := newTxTraceBuffer(rec, nil)
		buf.flush()

		var wg sync.WaitGroup
		state := choreo.TraceState{TraceID: "t1"}
		for range 8 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				buf.recordStep("orders", state, &choreo.Step{Kind: choreo.KindCommand, Name: "PlaceOrder"})
				buf.bindTraceState("k", state)
				buf.bindTraceStateIfAbsent("k", state)
				buf.discard()
			}()
		}
		wg.Wait()
		if _, err := rec.Compile(); err == nil {
			t.Fatal("expected settled concurrent errors to be recorded")
		}
	})
}
