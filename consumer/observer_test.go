package consumer

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
	"uuid"
)

type recordingObserver struct {
	mu           sync.Mutex
	batches      []BatchStats
	heartbeats   []DaemonStats
	degraded     []DegradedStats
	poison       []PoisonBatchStats
	rebalances   []map[string]uuid.UUID
	unregistered []UnregisteredHandlerStats
}

//nolint:gocritic // hugeParam: test mock implementation
func (r *recordingObserver) OnBatchProcessed(_ context.Context, stats BatchStats) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.batches = append(r.batches, stats)
}

func (r *recordingObserver) OnHeartbeat(_ context.Context, stats DaemonStats) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.heartbeats = append(r.heartbeats, stats)
}

func (r *recordingObserver) OnHandlerDegraded(_ context.Context, stats DegradedStats) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.degraded = append(r.degraded, stats)
}

func (r *recordingObserver) OnPoisonBatchSkipped(_ context.Context, stats PoisonBatchStats) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.poison = append(r.poison, stats)
}

func (r *recordingObserver) OnRebalance(_ context.Context, assignments map[string]uuid.UUID) {
	r.mu.Lock()
	defer r.mu.Unlock()
	copied := make(map[string]uuid.UUID, len(assignments))
	for k, v := range assignments {
		copied[k] = v
	}
	r.rebalances = append(r.rebalances, copied)
}

func (r *recordingObserver) OnUnregisteredHandlerAssigned(_ context.Context, stats UnregisteredHandlerStats) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.unregistered = append(r.unregistered, stats)
}

func (r *recordingObserver) Unregistered() []UnregisteredHandlerStats {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]UnregisteredHandlerStats(nil), r.unregistered...)
}

func (r *recordingObserver) Batches() []BatchStats {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]BatchStats(nil), r.batches...)
}

func (r *recordingObserver) Heartbeats() []DaemonStats {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]DaemonStats(nil), r.heartbeats...)
}

func (r *recordingObserver) Degraded() []DegradedStats {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]DegradedStats(nil), r.degraded...)
}

func (r *recordingObserver) PoisonSkipped() []PoisonBatchStats {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]PoisonBatchStats(nil), r.poison...)
}

func (r *recordingObserver) Rebalances() []map[string]uuid.UUID {
	r.mu.Lock()
	defer r.mu.Unlock()
	copied := make([]map[string]uuid.UUID, len(r.rebalances))
	for i, reb := range r.rebalances {
		m := make(map[string]uuid.UUID, len(reb))
		for k, v := range reb {
			m[k] = v
		}
		copied[i] = m
	}
	return copied
}

type partialCustomObserver struct {
	NoopObserver
	batches []BatchStats
}

//nolint:gocritic // hugeParam: test mock implementation
func (p *partialCustomObserver) OnBatchProcessed(_ context.Context, stats BatchStats) {
	p.batches = append(p.batches, stats)
}

func TestNoopObserver(_ *testing.T) {
	ctx := context.Background()
	noop := NoopObserver{}

	// Calling all methods must not panic
	noop.OnBatchProcessed(ctx, BatchStats{
		HandlerName:        "test",
		StartTransactionID: 0,
		StartPosition:      0,
		LastTransactionID:  42,
		LastPosition:       10,
		HeadTransactionID:  42,
		HeadPosition:       10,
		Lag:                0,
		EventsRead:         10,
		EventsHandled:      10,
		Duration:           time.Millisecond,
		Error:              errors.New("err"),
	})
	noop.OnHeartbeat(ctx, DaemonStats{
		InstanceID: uuid.New(),
		IsLeader:   true,
	})
	noop.OnHandlerDegraded(ctx, DegradedStats{
		HandlerName:         "test",
		ConsecutiveFailures: 2,
		FirstFailureAt:      time.Now(),
		LastError:           errors.New("degraded"),
	})
	noop.OnPoisonBatchSkipped(ctx, PoisonBatchStats{
		HandlerName:         "test",
		TargetTransactionID: 42,
		TargetPosition:      10,
		EventCount:          1,
		Cause:               errors.New("poison"),
	})
	noop.OnRebalance(ctx, map[string]uuid.UUID{"test": uuid.New()})
	noop.OnUnregisteredHandlerAssigned(ctx, UnregisteredHandlerStats{InstanceID: uuid.New(), HandlerName: "missing"})
}

func TestEmbeddedNoopObserver(t *testing.T) {
	ctx := context.Background()
	custom := &partialCustomObserver{}

	// Custom implements Observer through embedding
	var observer Observer = custom

	observer.OnBatchProcessed(ctx, BatchStats{HandlerName: "p1", EventsHandled: 3})
	observer.OnHeartbeat(ctx, DaemonStats{InstanceID: uuid.New(), IsLeader: false})
	observer.OnHandlerDegraded(ctx, DegradedStats{HandlerName: "p1"})
	observer.OnPoisonBatchSkipped(ctx, PoisonBatchStats{HandlerName: "p1", TargetTransactionID: 5, TargetPosition: 2})
	observer.OnRebalance(ctx, map[string]uuid.UUID{"p1": uuid.New()})
	observer.OnUnregisteredHandlerAssigned(ctx, UnregisteredHandlerStats{InstanceID: uuid.New(), HandlerName: "missing"})

	if len(custom.batches) != 1 {
		t.Fatalf("batches len = %d, want 1", len(custom.batches))
	}
	if custom.batches[0].HandlerName != "p1" || custom.batches[0].EventsHandled != 3 {
		t.Fatalf("unexpected batch stats: %+v", custom.batches[0])
	}
}

func TestMultiObserver_Construction(t *testing.T) {
	t.Run("empty returns ErrEmptyObservers", func(t *testing.T) {
		if _, err := MultiObserver(); !errors.Is(err, ErrEmptyObservers) {
			t.Fatalf("MultiObserver() error = %v, want ErrEmptyObservers", err)
		}
	})

	t.Run("untyped nil returns ErrNilObserver", func(t *testing.T) {
		if _, err := MultiObserver(nil); !errors.Is(err, ErrNilObserver) {
			t.Fatalf("MultiObserver(nil) error = %v, want ErrNilObserver", err)
		}
		rec := &recordingObserver{}
		if _, err := MultiObserver(rec, nil); !errors.Is(err, ErrNilObserver) {
			t.Fatalf("MultiObserver(rec, nil) error = %v, want ErrNilObserver", err)
		}
	})

	t.Run("typed nil returns ErrNilObserver", func(t *testing.T) {
		var typedNil *recordingObserver
		if _, err := MultiObserver(typedNil); !errors.Is(err, ErrNilObserver) {
			t.Fatalf("MultiObserver(typedNil) error = %v, want ErrNilObserver", err)
		}
	})

	t.Run("empty or nil nested multiObserver rejected", func(t *testing.T) {
		if _, err := MultiObserver(multiObserver{}); !errors.Is(err, ErrEmptyObservers) {
			t.Fatalf("MultiObserver(empty multiObserver) error = %v, want ErrEmptyObservers", err)
		}
		var nilMulti multiObserver
		if _, err := MultiObserver(nilMulti); !errors.Is(err, ErrNilObserver) {
			t.Fatalf("MultiObserver(nil multiObserver) error = %v, want ErrNilObserver", err)
		}
		rec := &recordingObserver{}
		if _, err := MultiObserver(multiObserver{rec, nil}); !errors.Is(err, ErrNilObserver) {
			t.Fatalf("MultiObserver(multiObserver with nil) error = %v, want ErrNilObserver", err)
		}
		var typedNil *recordingObserver
		if _, err := MultiObserver(multiObserver{rec, typedNil}); !errors.Is(err, ErrNilObserver) {
			t.Fatalf("MultiObserver(multiObserver with typed nil) error = %v, want ErrNilObserver", err)
		}
	})

	t.Run("single observer unwrapped", func(t *testing.T) {
		rec := &recordingObserver{}
		mo, err := MultiObserver(rec)
		if err != nil {
			t.Fatalf("MultiObserver(rec) error = %v, want nil", err)
		}
		if mo != rec {
			t.Fatalf("MultiObserver(rec) = %v, want %v", mo, rec)
		}
	})

	t.Run("multiple observers preserved", func(t *testing.T) {
		rec1 := &recordingObserver{}
		rec2 := &recordingObserver{}
		mo, err := MultiObserver(rec1, rec2)
		if err != nil {
			t.Fatalf("MultiObserver(rec1, rec2) error = %v, want nil", err)
		}

		multi, ok := mo.(multiObserver)
		if !ok {
			t.Fatalf("MultiObserver(rec1, rec2) type = %T, want multiObserver", mo)
		}
		if len(multi) != 2 {
			t.Fatalf("multiObserver len = %d, want 2", len(multi))
		}
		if multi[0] != rec1 || multi[1] != rec2 {
			t.Fatalf("multiObserver elements mismatch")
		}
	})

	t.Run("nested multiObservers flattened", func(t *testing.T) {
		rec1 := &recordingObserver{}
		rec2 := &recordingObserver{}
		rec3 := &recordingObserver{}
		rec4 := &recordingObserver{}

		nested1, err := MultiObserver(rec1, rec2)
		if err != nil {
			t.Fatalf("MultiObserver(rec1, rec2) error = %v", err)
		}
		nested2, err := MultiObserver(rec3, rec4)
		if err != nil {
			t.Fatalf("MultiObserver(rec3, rec4) error = %v", err)
		}
		combined, err := MultiObserver(nested1, nested2)
		if err != nil {
			t.Fatalf("MultiObserver(nested1, nested2) error = %v", err)
		}

		multi, ok := combined.(multiObserver)
		if !ok {
			t.Fatalf("combined type = %T, want multiObserver", combined)
		}
		if len(multi) != 4 {
			t.Fatalf("flattened len = %d, want 4", len(multi))
		}
		if multi[0] != rec1 || multi[1] != rec2 || multi[2] != rec3 || multi[3] != rec4 {
			t.Fatalf("flattened elements mismatch")
		}
	})
}

func TestMultiObserver_Fanout(t *testing.T) {
	ctx := context.Background()
	rec1 := &recordingObserver{}
	rec2 := &recordingObserver{}
	mo, err := MultiObserver(rec1, rec2)
	if err != nil {
		t.Fatalf("MultiObserver(rec1, rec2) error = %v", err)
	}

	instanceID := uuid.New()

	batch := BatchStats{
		HandlerName:        "proj_test",
		StartTransactionID: 10,
		StartPosition:      10,
		LastTransactionID:  20,
		LastPosition:       20,
		HeadTransactionID:  25,
		HeadPosition:       25,
		Lag:                5,
		EventsRead:         10,
		EventsHandled:      10,
		Duration:           5 * time.Millisecond,
		Detached:           true,
		IsReactor:          true,
		Error:              nil,
	}
	daemonStats := DaemonStats{
		InstanceID: instanceID,
		IsLeader:   true,
	}
	degraded := DegradedStats{
		HandlerName:         "proj_test",
		ConsecutiveFailures: 1,
		IsReactor:           true,
		LastError:           errors.New("transient"),
	}
	poison := PoisonBatchStats{
		HandlerName:         "proj_test",
		TargetTransactionID: 21,
		TargetPosition:      21,
		EventCount:          1,
		IsReactor:           true,
		Cause:               errors.New("bad event"),
	}
	assignments := map[string]uuid.UUID{
		"proj_test": instanceID,
	}
	unregistered := UnregisteredHandlerStats{
		InstanceID:  instanceID,
		HandlerName: "missing_handler",
	}

	mo.OnBatchProcessed(ctx, batch)
	mo.OnHeartbeat(ctx, daemonStats)
	mo.OnHandlerDegraded(ctx, degraded)
	mo.OnPoisonBatchSkipped(ctx, poison)
	mo.OnRebalance(ctx, assignments)
	mo.OnUnregisteredHandlerAssigned(ctx, unregistered)

	for idx, rec := range []*recordingObserver{rec1, rec2} {
		if len(rec.batches) != 1 || rec.batches[0] != batch {
			t.Fatalf("rec[%d] batch = %+v, want %+v", idx, rec.batches, batch)
		}
		if len(rec.heartbeats) != 1 || rec.heartbeats[0] != daemonStats {
			t.Fatalf("rec[%d] heartbeat = %+v, want %+v", idx, rec.heartbeats, daemonStats)
		}
		if len(rec.degraded) != 1 || rec.degraded[0] != degraded {
			t.Fatalf("rec[%d] degraded = %+v, want %+v", idx, rec.degraded, degraded)
		}
		if len(rec.poison) != 1 || rec.poison[0] != poison {
			t.Fatalf("rec[%d] poison = %+v, want %+v", idx, rec.poison, poison)
		}
		if len(rec.rebalances) != 1 || rec.rebalances[0]["proj_test"] != instanceID {
			t.Fatalf("rec[%d] rebalance = %+v, want %+v", idx, rec.rebalances, assignments)
		}
		if len(rec.unregistered) != 1 || rec.unregistered[0] != unregistered {
			t.Fatalf("rec[%d] unregistered = %+v, want %+v", idx, rec.unregistered, unregistered)
		}
	}
}
