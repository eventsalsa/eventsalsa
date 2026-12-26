package persistence

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"eventsalsa.dev/cqrs/command"
)

type observerCtxKey string

type observerTestState struct {
	ID    string
	Count int
	Tags  []string
}

type observerTestEvent struct {
	Tag   string
	Delta int
}

type observerTestCmd struct {
	ID     string
	Events []observerTestEvent
	Err    error
	Panic  any
}

func newObserverTestDecider() Decider[observerTestState, observerTestEvent] {
	return Decider[observerTestState, observerTestEvent]{
		Initial: func(id string) observerTestState {
			return observerTestState{ID: id}
		},
		Evolve: func(state observerTestState, event observerTestEvent) observerTestState {
			state.Count += event.Delta
			state.Tags = append(state.Tags, event.Tag)
			return state
		},
	}
}

type stubStateRepo struct {
	loadFn func(ctx context.Context, id string) (observerTestState, int64, error)
	saveFn func(ctx context.Context, id string, expectedVersion int64, state observerTestState) error
}

func (r *stubStateRepo) Load(ctx context.Context, id string) (observerTestState, int64, error) {
	return r.loadFn(ctx, id)
}

func (r *stubStateRepo) Save(ctx context.Context, id string, expectedVersion int64, state observerTestState) error {
	return r.saveFn(ctx, id, expectedVersion, state)
}

type stubEventRepo struct {
	loadFn   func(ctx context.Context, id string) ([]observerTestEvent, int64, error)
	appendFn func(ctx context.Context, id string, expectedVersion int64, events []observerTestEvent) error
}

func (r *stubEventRepo) Load(ctx context.Context, id string) ([]observerTestEvent, int64, error) {
	return r.loadFn(ctx, id)
}

func (r *stubEventRepo) Append(ctx context.Context, id string, expectedVersion int64, events []observerTestEvent) error {
	return r.appendFn(ctx, id, expectedVersion, events)
}

func TestObserveAdapterValidation(t *testing.T) {
	validAdapter := FromStateRepository(&stubStateRepo{
		loadFn: func(context.Context, string) (observerTestState, int64, error) {
			return observerTestState{}, 0, ErrNotFound
		},
		saveFn: func(context.Context, string, int64, observerTestState) error {
			return nil
		},
	}, newObserverTestDecider())

	validObs := AdapterObserver[observerTestState, observerTestEvent]{
		AfterExec: func(context.Context, string, error) {},
	}

	t.Run("adapter construction error", func(t *testing.T) {
		badAdapter := FromStateRepository[observerTestState, observerTestEvent](nil, newObserverTestDecider())
		_, err := ObserveAdapter(badAdapter, validObs)
		if !errors.Is(err, ErrNilRepository) {
			t.Fatalf("got err %v, want %v", err, ErrNilRepository)
		}
	})

	t.Run("zero-value adapter", func(t *testing.T) {
		var zero Adapter[observerTestState, observerTestEvent]
		_, err := ObserveAdapter(zero, validObs)
		if !errors.Is(err, ErrNilAdapter) {
			t.Fatalf("got err %v, want %v", err, ErrNilAdapter)
		}
	})

	t.Run("empty observer", func(t *testing.T) {
		_, err := ObserveAdapter(validAdapter, AdapterObserver[observerTestState, observerTestEvent]{})
		if !errors.Is(err, ErrNilObserver) {
			t.Fatalf("got err %v, want %v", err, ErrNilObserver)
		}
	})

	t.Run("nil context on direct exec", func(t *testing.T) {
		var beforeCalled, afterExecCalled bool
		observed, err := ObserveAdapter(validAdapter, AdapterObserver[observerTestState, observerTestEvent]{
			BeforeExec: func(ctx context.Context, _ string) context.Context {
				beforeCalled = true
				return ctx
			},
			AfterExec: func(context.Context, string, error) {
				afterExecCalled = true
			},
		})
		if err != nil {
			t.Fatalf("ObserveAdapter failed: %v", err)
		}
		var nilCtx context.Context
		err = observed.exec(nilCtx, "agg-1", func(observerTestState) ([]observerTestEvent, error) {
			t.Fatal("decide must not be called when ctx is nil")
			return nil, nil
		})
		if !errors.Is(err, ErrNilContext) {
			t.Fatalf("got err %v, want %v", err, ErrNilContext)
		}
		if beforeCalled || afterExecCalled {
			t.Fatalf("unexpected callbacks: before=%v afterExec=%v", beforeCalled, afterExecCalled)
		}
	})
}

func TestObserveAdapterHappyPathAndContextPropagation(t *testing.T) {
	const key observerCtxKey = "trace-id"
	var (
		order     []string
		loadVal   any
		decideVal any
		saveVal   any
		afterVal  any
		saved     observerTestState
	)

	repo := &stubStateRepo{
		loadFn: func(ctx context.Context, id string) (observerTestState, int64, error) {
			order = append(order, "load")
			loadVal = ctx.Value(key)
			return observerTestState{ID: id}, 0, ErrNotFound
		},
		saveFn: func(ctx context.Context, id string, expectedVersion int64, state observerTestState) error {
			order = append(order, "persist")
			saveVal = ctx.Value(key)
			saved = state
			return nil
		},
	}

	base := FromStateRepository(repo, newObserverTestDecider())
	observed, err := ObserveAdapter(base, AdapterObserver[observerTestState, observerTestEvent]{
		BeforeExec: func(ctx context.Context, id string) context.Context {
			order = append(order, "BeforeExec:"+id)
			return context.WithValue(ctx, key, "trace-123")
		},
		AfterDecide: func(ctx context.Context, id string, events []observerTestEvent) error {
			order = append(order, fmt.Sprintf("AfterDecide:%s:%d", id, len(events)))
			decideVal = ctx.Value(key)
			return nil
		},
		AfterExec: func(ctx context.Context, id string, err error) {
			order = append(order, fmt.Sprintf("AfterExec:%s:%v", id, err))
			afterVal = ctx.Value(key)
		},
	})
	if err != nil {
		t.Fatalf("ObserveAdapter failed: %v", err)
	}

	handler, err := NewCommandHandler(observed, func(c observerTestCmd) string { return c.ID }, func(s observerTestState, c observerTestCmd) ([]observerTestEvent, error) {
		order = append(order, "decide")
		return c.Events, nil
	})
	if err != nil {
		t.Fatalf("NewCommandHandler failed: %v", err)
	}

	if err := handler.Handle(context.Background(), observerTestCmd{
		ID:     "order-1",
		Events: []observerTestEvent{{Tag: "created", Delta: 2}},
	}); err != nil {
		t.Fatalf("Handle failed: %v", err)
	}

	wantOrder := []string{
		"BeforeExec:order-1",
		"load",
		"decide",
		"AfterDecide:order-1:1",
		"persist",
		"AfterExec:order-1:<nil>",
	}
	if !slices.Equal(order, wantOrder) {
		t.Fatalf("callback order = %v, want %v", order, wantOrder)
	}
	for name, val := range map[string]any{
		"load":        loadVal,
		"AfterDecide": decideVal,
		"persist":     saveVal,
		"AfterExec":   afterVal,
	} {
		if val != "trace-123" {
			t.Fatalf("%s ctx value = %v, want trace-123", name, val)
		}
	}
	if saved.Count != 2 || !slices.Equal(saved.Tags, []string{"created"}) {
		t.Fatalf("saved state = %+v, want Count=2 Tags=[created]", saved)
	}
}

func TestObserveAdapterBeforeExecNilContext(t *testing.T) {
	var calledDecide, calledAfterDecide, calledPersist, calledAfterExec bool
	repo := &stubStateRepo{
		loadFn: func(context.Context, string) (observerTestState, int64, error) {
			t.Fatal("Load must not run when BeforeExec returns nil")
			return observerTestState{}, 0, nil
		},
		saveFn: func(context.Context, string, int64, observerTestState) error {
			calledPersist = true
			return nil
		},
	}

	observed, err := ObserveAdapter(FromStateRepository(repo, newObserverTestDecider()), AdapterObserver[observerTestState, observerTestEvent]{
		BeforeExec: func(context.Context, string) context.Context {
			return nil
		},
		AfterDecide: func(context.Context, string, []observerTestEvent) error {
			calledAfterDecide = true
			return nil
		},
		AfterExec: func(context.Context, string, error) {
			calledAfterExec = true
		},
	})
	if err != nil {
		t.Fatalf("ObserveAdapter failed: %v", err)
	}

	handler := MustNewCommandHandler(observed, func(c observerTestCmd) string { return c.ID }, func(observerTestState, observerTestCmd) ([]observerTestEvent, error) {
		calledDecide = true
		return []observerTestEvent{{Tag: "x", Delta: 1}}, nil
	})

	err = handler.Handle(context.Background(), observerTestCmd{ID: "agg-1"})
	if !errors.Is(err, ErrNilContext) {
		t.Fatalf("got err %v, want %v", err, ErrNilContext)
	}
	if calledDecide || calledAfterDecide || calledPersist || calledAfterExec {
		t.Fatalf("unexpected callbacks: decide=%v afterDecide=%v persist=%v afterExec=%v",
			calledDecide, calledAfterDecide, calledPersist, calledAfterExec)
	}
}

func TestObserveAdapterReadOnlySliceIsolation(t *testing.T) {
	var persistedTags []string
	repo := &stubStateRepo{
		loadFn: func(context.Context, string) (observerTestState, int64, error) {
			return observerTestState{}, 0, ErrNotFound
		},
		saveFn: func(_ context.Context, _ string, _ int64, state observerTestState) error {
			persistedTags = slices.Clone(state.Tags)
			return nil
		},
	}

	observed, err := ObserveAdapter(FromStateRepository(repo, newObserverTestDecider()), AdapterObserver[observerTestState, observerTestEvent]{
		AfterDecide: func(_ context.Context, _ string, events []observerTestEvent) error {
			events[0].Tag = "tampered"
			events[0].Delta = 999
			_ = append(events, observerTestEvent{Tag: "extra", Delta: 100})
			return nil
		},
	})
	if err != nil {
		t.Fatalf("ObserveAdapter failed: %v", err)
	}

	backing := make([]observerTestEvent, 1, 2)
	backing[0] = observerTestEvent{Tag: "original", Delta: 1}
	handler := MustNewCommandHandler(observed, func(c observerTestCmd) string { return c.ID }, func(_ observerTestState, _ observerTestCmd) ([]observerTestEvent, error) {
		return backing, nil
	})

	if err := handler.Handle(context.Background(), observerTestCmd{ID: "agg-1"}); err != nil {
		t.Fatalf("Handle failed: %v", err)
	}

	if !slices.Equal(persistedTags, []string{"original"}) {
		t.Fatalf("persisted tags = %v, want [original]", persistedTags)
	}
	if backing[0].Tag != "original" || backing[0].Delta != 1 || backing[:2][1].Tag != "" {
		t.Fatalf("backing slice was mutated: %+v", backing[:2])
	}
}

func TestObserveAdapterAfterDecideErrorAbortsPersistence(t *testing.T) {
	sentinel := errors.New("observer rejected")
	var persisted bool
	var afterExecErr error

	repo := &stubStateRepo{
		loadFn: func(context.Context, string) (observerTestState, int64, error) {
			return observerTestState{}, 0, ErrNotFound
		},
		saveFn: func(context.Context, string, int64, observerTestState) error {
			persisted = true
			return nil
		},
	}

	observed, err := ObserveAdapter(FromStateRepository(repo, newObserverTestDecider()), AdapterObserver[observerTestState, observerTestEvent]{
		AfterDecide: func(context.Context, string, []observerTestEvent) error {
			return sentinel
		},
		AfterExec: func(_ context.Context, _ string, err error) {
			afterExecErr = err
		},
	})
	if err != nil {
		t.Fatalf("ObserveAdapter failed: %v", err)
	}

	handler := MustNewCommandHandler(observed, func(c observerTestCmd) string { return c.ID }, func(_ observerTestState, c observerTestCmd) ([]observerTestEvent, error) {
		return c.Events, nil
	})

	err = handler.Handle(context.Background(), observerTestCmd{
		ID:     "agg-1",
		Events: []observerTestEvent{{Tag: "e1", Delta: 1}},
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("Handle err = %v, want %v", err, sentinel)
	}
	if persisted {
		t.Fatal("Save must not run when AfterDecide returns an error")
	}
	if !errors.Is(afterExecErr, sentinel) {
		t.Fatalf("AfterExec err = %v, want %v", afterExecErr, sentinel)
	}
}

func TestObserveAdapterDecideErrorSkipsAfterDecideAndPersist(t *testing.T) {
	sentinel := errors.New("decide failed")
	var afterDecideCalled, persisted bool
	var afterExecErr error

	repo := &stubStateRepo{
		loadFn: func(context.Context, string) (observerTestState, int64, error) {
			return observerTestState{}, 0, ErrNotFound
		},
		saveFn: func(context.Context, string, int64, observerTestState) error {
			persisted = true
			return nil
		},
	}

	observed, err := ObserveAdapter(FromStateRepository(repo, newObserverTestDecider()), AdapterObserver[observerTestState, observerTestEvent]{
		AfterDecide: func(context.Context, string, []observerTestEvent) error {
			afterDecideCalled = true
			return nil
		},
		AfterExec: func(_ context.Context, _ string, err error) {
			afterExecErr = err
		},
	})
	if err != nil {
		t.Fatalf("ObserveAdapter failed: %v", err)
	}

	handler := MustNewCommandHandler(observed, func(c observerTestCmd) string { return c.ID }, func(_ observerTestState, c observerTestCmd) ([]observerTestEvent, error) {
		return nil, c.Err
	})

	err = handler.Handle(context.Background(), observerTestCmd{ID: "agg-1", Err: sentinel})
	if !errors.Is(err, sentinel) {
		t.Fatalf("Handle err = %v, want %v", err, sentinel)
	}
	if afterDecideCalled || persisted {
		t.Fatalf("unexpected calls: afterDecide=%v persisted=%v", afterDecideCalled, persisted)
	}
	if !errors.Is(afterExecErr, sentinel) {
		t.Fatalf("AfterExec err = %v, want %v", afterExecErr, sentinel)
	}
}

func TestObserveAdapterPersistenceErrorsFlowToAfterExec(t *testing.T) {
	t.Run("FromStateRepository load error skips decide and AfterDecide", func(t *testing.T) {
		loadErr := errors.New("db unavailable")
		for _, tc := range []struct {
			name    string
			retErr  error
			retVer  int64
			wantErr error
		}{
			{name: "load error", retErr: loadErr, wantErr: loadErr},
			{name: "negative version", retVer: -1, wantErr: ErrInvalidVersion},
		} {
			t.Run(tc.name, func(t *testing.T) {
				var decideCalled, afterDecideCalled bool
				var afterExecErr error
				repo := &stubStateRepo{
					loadFn: func(context.Context, string) (observerTestState, int64, error) {
						return observerTestState{}, tc.retVer, tc.retErr
					},
					saveFn: func(context.Context, string, int64, observerTestState) error {
						t.Fatal("Save must not run on load error")
						return nil
					},
				}

				observed, err := ObserveAdapter(FromStateRepository(repo, newObserverTestDecider()), AdapterObserver[observerTestState, observerTestEvent]{
					AfterDecide: func(context.Context, string, []observerTestEvent) error {
						afterDecideCalled = true
						return nil
					},
					AfterExec: func(_ context.Context, _ string, err error) {
						afterExecErr = err
					},
				})
				if err != nil {
					t.Fatalf("ObserveAdapter failed: %v", err)
				}

				handler := MustNewCommandHandler(observed, func(c observerTestCmd) string { return c.ID }, func(_ observerTestState, c observerTestCmd) ([]observerTestEvent, error) {
					decideCalled = true
					return c.Events, nil
				})

				err = handler.Handle(context.Background(), observerTestCmd{
					ID:     "agg-1",
					Events: []observerTestEvent{{Tag: "e1", Delta: 1}},
				})
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("Handle err = %v, want %v", err, tc.wantErr)
				}
				if decideCalled || afterDecideCalled {
					t.Fatalf("unexpected callbacks: decide=%v afterDecide=%v", decideCalled, afterDecideCalled)
				}
				if !errors.Is(afterExecErr, tc.wantErr) {
					t.Fatalf("AfterExec err = %v, want %v", afterExecErr, tc.wantErr)
				}
			})
		}
	})

	t.Run("FromEventRepository happy path and OCC conflict", func(t *testing.T) {
		var appended []observerTestEvent
		var afterDecideTags []string
		var afterExecCalls []error
		var failConflict bool

		repo := &stubEventRepo{
			loadFn: func(context.Context, string) ([]observerTestEvent, int64, error) {
				return []observerTestEvent{{Tag: "seed", Delta: 1}}, 1, nil
			},
			appendFn: func(_ context.Context, _ string, expectedVersion int64, events []observerTestEvent) error {
				if expectedVersion != 1 {
					return fmt.Errorf("unexpected version %d", expectedVersion)
				}
				if failConflict {
					return ErrConcurrencyConflict
				}
				appended = slices.Clone(events)
				return nil
			},
		}

		observed, err := ObserveAdapter(FromEventRepository(repo, newObserverTestDecider()), AdapterObserver[observerTestState, observerTestEvent]{
			AfterDecide: func(_ context.Context, _ string, events []observerTestEvent) error {
				for _, ev := range events {
					afterDecideTags = append(afterDecideTags, ev.Tag)
				}
				return nil
			},
			AfterExec: func(_ context.Context, _ string, err error) {
				afterExecCalls = append(afterExecCalls, err)
			},
		})
		if err != nil {
			t.Fatalf("ObserveAdapter failed: %v", err)
		}

		handler := MustNewCommandHandler(observed, func(c observerTestCmd) string { return c.ID }, func(s observerTestState, c observerTestCmd) ([]observerTestEvent, error) {
			if s.Count != 1 {
				return nil, fmt.Errorf("unexpected folded count %d", s.Count)
			}
			return c.Events, nil
		})

		if err := handler.Handle(context.Background(), observerTestCmd{
			ID:     "agg-1",
			Events: []observerTestEvent{{Tag: "added", Delta: 2}},
		}); err != nil {
			t.Fatalf("Handle failed: %v", err)
		}
		if len(appended) != 1 || appended[0].Tag != "added" || !slices.Equal(afterDecideTags, []string{"added"}) {
			t.Fatalf("appended=%+v afterDecideTags=%v", appended, afterDecideTags)
		}

		failConflict = true
		err = handler.Handle(context.Background(), observerTestCmd{
			ID:     "agg-1",
			Events: []observerTestEvent{{Tag: "conflict", Delta: 3}},
		})
		if !errors.Is(err, ErrConcurrencyConflict) {
			t.Fatalf("Handle err = %v, want %v", err, ErrConcurrencyConflict)
		}
		if len(afterExecCalls) != 2 || afterExecCalls[0] != nil || !errors.Is(afterExecCalls[1], ErrConcurrencyConflict) {
			t.Fatalf("afterExecCalls = %v, want [nil ErrConcurrencyConflict]", afterExecCalls)
		}
	})

	t.Run("FromStateRepository OCC conflict", func(t *testing.T) {
		var afterExecErr error
		repo := &stubStateRepo{
			loadFn: func(context.Context, string) (observerTestState, int64, error) {
				return observerTestState{ID: "agg-1"}, 3, nil
			},
			saveFn: func(context.Context, string, int64, observerTestState) error {
				return ErrConcurrencyConflict
			},
		}

		observed, err := ObserveAdapter(FromStateRepository(repo, newObserverTestDecider()), AdapterObserver[observerTestState, observerTestEvent]{
			AfterExec: func(_ context.Context, _ string, err error) {
				afterExecErr = err
			},
		})
		if err != nil {
			t.Fatalf("ObserveAdapter failed: %v", err)
		}

		handler := MustNewCommandHandler(observed, func(c observerTestCmd) string { return c.ID }, func(_ observerTestState, c observerTestCmd) ([]observerTestEvent, error) {
			return c.Events, nil
		})

		err = handler.Handle(context.Background(), observerTestCmd{
			ID:     "agg-1",
			Events: []observerTestEvent{{Tag: "e1", Delta: 1}},
		})
		if !errors.Is(err, ErrConcurrencyConflict) {
			t.Fatalf("Handle err = %v, want %v", err, ErrConcurrencyConflict)
		}
		if !errors.Is(afterExecErr, ErrConcurrencyConflict) {
			t.Fatalf("AfterExec err = %v, want %v", afterExecErr, ErrConcurrencyConflict)
		}
	})

	t.Run("NewAdapter rollback error", func(t *testing.T) {
		rollbackErr := errors.New("tx rollback")
		var afterExecErr error
		base := NewAdapter(func(ctx context.Context, id string, decide func(observerTestState) ([]observerTestEvent, error)) error {
			if _, err := decide(observerTestState{ID: id}); err != nil {
				return err
			}
			return rollbackErr
		})

		observed, err := ObserveAdapter(base, AdapterObserver[observerTestState, observerTestEvent]{
			AfterExec: func(_ context.Context, _ string, err error) {
				afterExecErr = err
			},
		})
		if err != nil {
			t.Fatalf("ObserveAdapter failed: %v", err)
		}

		handler := MustNewCommandHandler(observed, func(c observerTestCmd) string { return c.ID }, func(_ observerTestState, c observerTestCmd) ([]observerTestEvent, error) {
			return c.Events, nil
		})

		err = handler.Handle(context.Background(), observerTestCmd{
			ID:     "agg-1",
			Events: []observerTestEvent{{Tag: "e1", Delta: 1}},
		})
		if !errors.Is(err, rollbackErr) {
			t.Fatalf("Handle err = %v, want %v", err, rollbackErr)
		}
		if !errors.Is(afterExecErr, rollbackErr) {
			t.Fatalf("AfterExec err = %v, want %v", afterExecErr, rollbackErr)
		}
	})
}

func TestObserveAdapterZeroEventNoOp(t *testing.T) {
	var (
		afterDecideCalled bool
		afterDecideLen    = -1
		persisted         bool
		afterExecCalled   bool
		afterExecErr      error
	)

	repo := &stubStateRepo{
		loadFn: func(context.Context, string) (observerTestState, int64, error) {
			return observerTestState{}, 0, ErrNotFound
		},
		saveFn: func(context.Context, string, int64, observerTestState) error {
			persisted = true
			return nil
		},
	}

	observed, err := ObserveAdapter(FromStateRepository(repo, newObserverTestDecider()), AdapterObserver[observerTestState, observerTestEvent]{
		AfterDecide: func(_ context.Context, _ string, events []observerTestEvent) error {
			afterDecideCalled = true
			afterDecideLen = len(events)
			return nil
		},
		AfterExec: func(_ context.Context, _ string, err error) {
			afterExecCalled = true
			afterExecErr = err
		},
	})
	if err != nil {
		t.Fatalf("ObserveAdapter failed: %v", err)
	}

	handler := MustNewCommandHandler(observed, func(c observerTestCmd) string { return c.ID }, func(observerTestState, observerTestCmd) ([]observerTestEvent, error) {
		return nil, nil
	})

	if err := handler.Handle(context.Background(), observerTestCmd{ID: "agg-1"}); err != nil {
		t.Fatalf("Handle failed: %v", err)
	}
	if !afterDecideCalled || afterDecideLen != 0 {
		t.Fatalf("AfterDecide called=%v len=%d, want true and 0", afterDecideCalled, afterDecideLen)
	}
	if persisted {
		t.Fatal("Save must not run for zero-event no-op")
	}
	if !afterExecCalled || afterExecErr != nil {
		t.Fatalf("AfterExec called=%v err=%v, want true and nil", afterExecCalled, afterExecErr)
	}
}

func TestObserveAdapterInternalRetryClearsToNoOp(t *testing.T) {
	var seen [][]string
	var afterExecCalls int
	var afterExecErr error
	base := NewAdapter(func(_ context.Context, id string, decide func(observerTestState) ([]observerTestEvent, error)) error {
		if _, err := decide(observerTestState{ID: id, Count: 0}); err != nil {
			return err
		}
		if _, err := decide(observerTestState{ID: id, Count: 1}); err != nil {
			return err
		}
		return nil
	})

	observed, err := ObserveAdapter(base, AdapterObserver[observerTestState, observerTestEvent]{
		AfterDecide: func(_ context.Context, _ string, events []observerTestEvent) error {
			tags := make([]string, len(events))
			for i, ev := range events {
				tags[i] = ev.Tag
			}
			seen = append(seen, tags)
			return nil
		},
		AfterExec: func(_ context.Context, _ string, err error) {
			afterExecCalls++
			afterExecErr = err
		},
	})
	if err != nil {
		t.Fatalf("ObserveAdapter failed: %v", err)
	}

	handler := MustNewCommandHandler(observed, func(c observerTestCmd) string { return c.ID }, func(state observerTestState, _ observerTestCmd) ([]observerTestEvent, error) {
		if state.Count == 0 {
			return []observerTestEvent{{Tag: "attempt-1", Delta: 1}}, nil
		}
		return nil, nil
	})

	if err := handler.Handle(context.Background(), observerTestCmd{ID: "agg-1"}); err != nil {
		t.Fatalf("Handle failed: %v", err)
	}

	if len(seen) != 2 || !slices.Equal(seen[0], []string{"attempt-1"}) || len(seen[1]) != 0 {
		t.Fatalf("observed retry events = %v, want [[attempt-1] []]", seen)
	}
	if afterExecCalls != 1 || afterExecErr != nil {
		t.Fatalf("AfterExec calls=%d err=%v, want 1 and nil", afterExecCalls, afterExecErr)
	}
}

func TestObserveAdapterPanicPropagation(t *testing.T) {
	type customPanic struct{ Code int }
	panicVal := customPanic{Code: 42}

	tests := []struct {
		name           string
		panicInDecide  bool
		panicInAfter   bool
		panicInPersist bool
	}{
		{name: "decide", panicInDecide: true},
		{name: "AfterDecide", panicInAfter: true},
		{name: "persist", panicInPersist: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var afterExecErr error
			repo := &stubStateRepo{
				loadFn: func(context.Context, string) (observerTestState, int64, error) {
					return observerTestState{}, 0, ErrNotFound
				},
				saveFn: func(context.Context, string, int64, observerTestState) error {
					if tc.panicInPersist {
						panic(panicVal)
					}
					return nil
				},
			}

			obs := AdapterObserver[observerTestState, observerTestEvent]{
				AfterExec: func(_ context.Context, _ string, err error) {
					afterExecErr = err
				},
			}
			if tc.panicInAfter {
				obs.AfterDecide = func(context.Context, string, []observerTestEvent) error {
					panic(panicVal)
				}
			}

			observed, err := ObserveAdapter(FromStateRepository(repo, newObserverTestDecider()), obs)
			if err != nil {
				t.Fatalf("ObserveAdapter failed: %v", err)
			}

			handler := MustNewCommandHandler(observed, func(c observerTestCmd) string { return c.ID }, func(_ observerTestState, c observerTestCmd) ([]observerTestEvent, error) {
				if tc.panicInDecide {
					panic(panicVal)
				}
				return c.Events, nil
			})

			var recovered any
			func() {
				defer func() { recovered = recover() }()
				if err := handler.Handle(context.Background(), observerTestCmd{
					ID:     "agg-1",
					Events: []observerTestEvent{{Tag: "e1", Delta: 1}},
				}); err != nil {
					t.Errorf("unexpected error instead of panic: %v", err)
				}
			}()

			if recovered != panicVal {
				t.Fatalf("recovered = %#v, want %#v", recovered, panicVal)
			}
			if afterExecErr == nil || !strings.Contains(afterExecErr.Error(), "panicked") {
				t.Fatalf("AfterExec err = %v, want non-nil panic error", afterExecErr)
			}
		})
	}
}

func TestObserveAdapterAbnormalTerminationGoexit(t *testing.T) {
	var (
		afterExecErr error
		done         = make(chan struct{})
	)

	repo := &stubStateRepo{
		loadFn: func(context.Context, string) (observerTestState, int64, error) {
			return observerTestState{}, 0, ErrNotFound
		},
		saveFn: func(context.Context, string, int64, observerTestState) error {
			runtime.Goexit()
			return nil
		},
	}

	observed, err := ObserveAdapter(FromStateRepository(repo, newObserverTestDecider()), AdapterObserver[observerTestState, observerTestEvent]{
		AfterExec: func(_ context.Context, _ string, err error) {
			afterExecErr = err
		},
	})
	if err != nil {
		t.Fatalf("ObserveAdapter failed: %v", err)
	}

	handler := MustNewCommandHandler(observed, func(c observerTestCmd) string { return c.ID }, func(_ observerTestState, c observerTestCmd) ([]observerTestEvent, error) {
		return c.Events, nil
	})

	go func() {
		defer close(done)
		if err := handler.Handle(context.Background(), observerTestCmd{
			ID:     "agg-1",
			Events: []observerTestEvent{{Tag: "e1", Delta: 1}},
		}); err != nil {
			t.Errorf("unexpected error instead of Goexit: %v", err)
		}
	}()
	<-done

	if afterExecErr == nil || !strings.Contains(afterExecErr.Error(), "terminated abnormally") {
		t.Fatalf("AfterExec err = %v, want abnormal termination error", afterExecErr)
	}
}

func TestObserveAdapterStackingAndConcurrency(t *testing.T) {
	var (
		mu          sync.Mutex
		order       []string
		outerCount  atomic.Int64
		innerCount  atomic.Int64
		persistRuns atomic.Int64
	)

	base := NewAdapter(func(_ context.Context, id string, decide func(observerTestState) ([]observerTestEvent, error)) error {
		if _, err := decide(observerTestState{ID: id}); err != nil {
			return err
		}
		persistRuns.Add(1)
		return nil
	})

	inner, err := ObserveAdapter(base, AdapterObserver[observerTestState, observerTestEvent]{
		BeforeExec: func(ctx context.Context, _ string) context.Context {
			mu.Lock()
			order = append(order, "inner:before")
			mu.Unlock()
			return ctx
		},
		AfterDecide: func(context.Context, string, []observerTestEvent) error {
			innerCount.Add(1)
			mu.Lock()
			order = append(order, "inner:afterDecide")
			mu.Unlock()
			return nil
		},
		AfterExec: func(context.Context, string, error) {
			mu.Lock()
			order = append(order, "inner:afterExec")
			mu.Unlock()
		},
	})
	if err != nil {
		t.Fatalf("inner ObserveAdapter failed: %v", err)
	}

	outer, err := ObserveAdapter(inner, AdapterObserver[observerTestState, observerTestEvent]{
		BeforeExec: func(ctx context.Context, _ string) context.Context {
			mu.Lock()
			order = append(order, "outer:before")
			mu.Unlock()
			return ctx
		},
		AfterDecide: func(context.Context, string, []observerTestEvent) error {
			outerCount.Add(1)
			mu.Lock()
			order = append(order, "outer:afterDecide")
			mu.Unlock()
			return nil
		},
		AfterExec: func(context.Context, string, error) {
			mu.Lock()
			order = append(order, "outer:afterExec")
			mu.Unlock()
		},
	})
	if err != nil {
		t.Fatalf("outer ObserveAdapter failed: %v", err)
	}

	bus, err := command.NewBus()
	if err != nil {
		t.Fatalf("NewBus failed: %v", err)
	}
	handler := MustNewCommandHandler(outer, func(c observerTestCmd) string { return c.ID }, func(_ observerTestState, c observerTestCmd) ([]observerTestEvent, error) {
		return c.Events, nil
	})
	command.MustRegister(bus, handler)

	if err := bus.Dispatch(context.Background(), observerTestCmd{
		ID:     "single",
		Events: []observerTestEvent{{Tag: "e1", Delta: 1}},
	}); err != nil {
		t.Fatalf("single Dispatch failed: %v", err)
	}

	wantOrder := []string{
		"outer:before",
		"inner:before",
		"outer:afterDecide",
		"inner:afterDecide",
		"inner:afterExec",
		"outer:afterExec",
	}
	if !slices.Equal(order, wantOrder) {
		t.Fatalf("stacked order = %v, want %v", order, wantOrder)
	}

	const workers = 16
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := range workers {
		go func(n int) {
			defer wg.Done()
			if err := bus.Dispatch(context.Background(), observerTestCmd{
				ID:     fmt.Sprintf("agg-%d", n),
				Events: []observerTestEvent{{Tag: "concurrent", Delta: 1}},
			}); err != nil {
				t.Errorf("concurrent Dispatch %d failed: %v", n, err)
			}
		}(i)
	}
	wg.Wait()

	wantTotal := int64(1 + workers)
	if innerCount.Load() != wantTotal || outerCount.Load() != wantTotal || persistRuns.Load() != wantTotal {
		t.Fatalf("counts inner=%d outer=%d persist=%d, want %d each",
			innerCount.Load(), outerCount.Load(), persistRuns.Load(), wantTotal)
	}
}

func TestObserveAdapterPartialObservers(t *testing.T) {
	base := FromStateRepository(&stubStateRepo{
		loadFn: func(context.Context, string) (observerTestState, int64, error) {
			return observerTestState{}, 0, ErrNotFound
		},
		saveFn: func(context.Context, string, int64, observerTestState) error {
			return nil
		},
	}, newObserverTestDecider())

	t.Run("BeforeExec only", func(t *testing.T) {
		var ran bool
		obs, err := ObserveAdapter(base, AdapterObserver[observerTestState, observerTestEvent]{
			BeforeExec: func(ctx context.Context, _ string) context.Context {
				ran = true
				return ctx
			},
		})
		if err != nil {
			t.Fatalf("ObserveAdapter failed: %v", err)
		}
		h := MustNewCommandHandler(obs, func(c observerTestCmd) string { return c.ID }, func(_ observerTestState, c observerTestCmd) ([]observerTestEvent, error) {
			return c.Events, nil
		})
		if err := h.Handle(context.Background(), observerTestCmd{ID: "a", Events: []observerTestEvent{{Tag: "t", Delta: 1}}}); err != nil {
			t.Fatalf("Handle failed: %v", err)
		}
		if !ran {
			t.Fatal("BeforeExec did not run")
		}
	})

	t.Run("AfterDecide only", func(t *testing.T) {
		var ran bool
		obs, err := ObserveAdapter(base, AdapterObserver[observerTestState, observerTestEvent]{
			AfterDecide: func(context.Context, string, []observerTestEvent) error {
				ran = true
				return nil
			},
		})
		if err != nil {
			t.Fatalf("ObserveAdapter failed: %v", err)
		}
		h := MustNewCommandHandler(obs, func(c observerTestCmd) string { return c.ID }, func(_ observerTestState, c observerTestCmd) ([]observerTestEvent, error) {
			return c.Events, nil
		})
		if err := h.Handle(context.Background(), observerTestCmd{ID: "a", Events: []observerTestEvent{{Tag: "t", Delta: 1}}}); err != nil {
			t.Fatalf("Handle failed: %v", err)
		}
		if !ran {
			t.Fatal("AfterDecide did not run")
		}
	})

	t.Run("AfterExec only", func(t *testing.T) {
		var ran bool
		obs, err := ObserveAdapter(base, AdapterObserver[observerTestState, observerTestEvent]{
			AfterExec: func(context.Context, string, error) {
				ran = true
			},
		})
		if err != nil {
			t.Fatalf("ObserveAdapter failed: %v", err)
		}
		h := MustNewCommandHandler(obs, func(c observerTestCmd) string { return c.ID }, func(_ observerTestState, c observerTestCmd) ([]observerTestEvent, error) {
			return c.Events, nil
		})
		if err := h.Handle(context.Background(), observerTestCmd{ID: "a", Events: []observerTestEvent{{Tag: "t", Delta: 1}}}); err != nil {
			t.Fatalf("Handle failed: %v", err)
		}
		if !ran {
			t.Fatal("AfterExec did not run")
		}
	})
}
