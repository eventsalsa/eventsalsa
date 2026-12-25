package spectest_test

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"eventsalsa.dev/spectest"
)

var (
	errOrderAlreadyPlaced = errors.New("order already placed")
	errOrderNotFound      = errors.New("order not found")
	errOrderConfirmed     = errors.New("order already confirmed")
)

type orderPlaced struct {
	CustomerID string
	Currency   string
}

type orderLineAdded struct {
	SKU            string
	Quantity       int
	UnitPriceCents int64
}

type orderConfirmed struct {
	ConfirmedAt time.Time
}

type placeOrder struct {
	CustomerID string
	Currency   string
}

type confirmOrder struct {
	ConfirmedAt time.Time
}

type orderState struct {
	ID         string
	CustomerID string
	Currency   string
	TotalCents int64
	Placed     bool
	Confirmed  bool
}

func initialOrder(id string) orderState {
	return orderState{ID: id}
}

func evolveOrder(s orderState, e any) orderState {
	switch ev := e.(type) {
	case orderPlaced:
		s.CustomerID = ev.CustomerID
		s.Currency = ev.Currency
		s.Placed = true
	case orderLineAdded:
		s.TotalCents += int64(ev.Quantity) * ev.UnitPriceCents
	case orderConfirmed:
		s.Confirmed = true
	}
	return s
}

func decidePlaceOrder(s orderState, cmd placeOrder) ([]any, error) {
	if s.Placed {
		return nil, errOrderAlreadyPlaced
	}
	return []any{orderPlaced(cmd)}, nil
}

func decideConfirmOrder(s orderState, cmd confirmOrder) ([]any, error) {
	if !s.Placed {
		return nil, errOrderNotFound
	}
	if s.Confirmed {
		return nil, nil // idempotent no-op
	}
	if s.TotalCents <= 0 {
		return nil, errOrderConfirmed
	}
	return []any{orderConfirmed(cmd)}, nil
}

func TestSpec_GivenWhenThen(t *testing.T) {
	t.Parallel()

	fixedNow := time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)
	spec := spectest.For(t, initialOrder, evolveOrder)

	// Empty Given via direct Spec.When propagates streamID and supports multi-event emission.
	type placeWithLineCmd struct {
		CustomerID string
		Currency   string
		SKU        string
		Qty        int
		Price      int64
	}
	decidePlaceWithLine := func(_ orderState, cmd placeWithLineCmd) ([]any, error) {
		return []any{
			orderPlaced{CustomerID: cmd.CustomerID, Currency: cmd.Currency},
			orderLineAdded{SKU: cmd.SKU, Quantity: cmd.Qty, UnitPriceCents: cmd.Price},
		}, nil
	}
	spec.When("ord-multi", placeWithLineCmd{
		CustomerID: "cust-1",
		Currency:   "EUR",
		SKU:        "tamper",
		Qty:        3,
		Price:      1500,
	}, decidePlaceWithLine).
		Then(
			orderPlaced{CustomerID: "cust-1", Currency: "EUR"},
			orderLineAdded{SKU: "tamper", Quantity: 3, UnitPriceCents: 1500},
		).
		ThenState(func(s orderState) {
			if s.ID != "ord-multi" || !s.Placed || s.TotalCents != 4500 {
				t.Fatalf("unexpected multi-event state: %+v", s)
			}
		})

	// Empty Given via direct Spec.When
	spec.When("ord-1", placeOrder{CustomerID: "cust-1", Currency: "EUR"}, decidePlaceOrder).
		Then(orderPlaced{CustomerID: "cust-1", Currency: "EUR"}).
		ThenState(func(s orderState) {
			if s.ID != "ord-1" || !s.Placed || s.CustomerID != "cust-1" || s.Currency != "EUR" {
				t.Fatalf("unexpected post-place state: %+v", s)
			}
		})

	// Given + When -> emitted events + state
	spec.Given(
		orderPlaced{CustomerID: "cust-1", Currency: "EUR"},
		orderLineAdded{SKU: "grinder", Quantity: 2, UnitPriceCents: 12900},
	).When("ord-1", confirmOrder{ConfirmedAt: fixedNow}, decideConfirmOrder).
		Then(orderConfirmed{ConfirmedAt: fixedNow}).
		ThenState(func(s orderState) {
			if !s.Confirmed || s.TotalCents != 25800 {
				t.Fatalf("unexpected confirmed state: %+v", s)
			}
		})

	// No-op confirmation when already confirmed
	spec.Given(
		orderPlaced{CustomerID: "cust-1", Currency: "EUR"},
		orderLineAdded{SKU: "grinder", Quantity: 1, UnitPriceCents: 12900},
		orderConfirmed{ConfirmedAt: fixedNow},
	).When("ord-1", confirmOrder{ConfirmedAt: fixedNow}, decideConfirmOrder).
		ThenNoEvents().
		Then()

	// Domain rejection on empty stream
	spec.Given().
		When("ord-1", confirmOrder{ConfirmedAt: fixedNow}, decideConfirmOrder).
		ThenError().
		ThenErrorIs(errOrderNotFound).
		ThenErrorCheck(func(err error) {
			if !errors.Is(err, errOrderNotFound) {
				t.Fatalf("unexpected error in check: %v", err)
			}
		})
}

func TestSpec_GivenClonesEventSlice(t *testing.T) {
	t.Parallel()

	fixedNow := time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)
	spec := spectest.For(t, initialOrder, evolveOrder)

	hist := []any{
		orderPlaced{CustomerID: "cust-1", Currency: "EUR"},
		orderLineAdded{SKU: "grinder", Quantity: 2, UnitPriceCents: 12900},
	}
	gs := spec.Given(hist...)

	hist[0] = orderPlaced{CustomerID: "mutated", Currency: "USD"}
	hist[1] = orderLineAdded{SKU: "other", Quantity: 1, UnitPriceCents: 100}

	gs.When("ord-1", confirmOrder{ConfirmedAt: fixedNow}, decideConfirmOrder).
		Then(orderConfirmed{ConfirmedAt: fixedNow}).
		ThenState(func(s orderState) {
			if s.CustomerID != "cust-1" || s.Currency != "EUR" || s.TotalCents != 25800 || !s.Confirmed {
				t.Fatalf("expected Given events to remain isolated from caller slice mutation, got state: %+v", s)
			}
		})
}

type recordingTB struct {
	testing.TB
	mu       sync.Mutex
	failed   bool
	skipped  bool
	msg      string
	errs     []string
	cleanups []func()
}

func (r *recordingTB) Helper() {}

func (r *recordingTB) Cleanup(f func()) {
	r.mu.Lock()
	r.cleanups = append(r.cleanups, f)
	r.mu.Unlock()
}

func (r *recordingTB) runCleanups() {
	for {
		r.mu.Lock()
		if len(r.cleanups) == 0 {
			r.mu.Unlock()
			return
		}
		fn := r.cleanups[len(r.cleanups)-1]
		r.cleanups = r.cleanups[:len(r.cleanups)-1]
		r.mu.Unlock()
		fn()
	}
}

func (r *recordingTB) Error(args ...any) {
	r.mu.Lock()
	r.failed = true
	msg := fmt.Sprint(args...)
	r.msg = msg
	r.errs = append(r.errs, msg)
	r.mu.Unlock()
}

func (r *recordingTB) Errorf(format string, args ...any) {
	r.mu.Lock()
	r.failed = true
	msg := fmt.Sprintf(format, args...)
	r.msg = msg
	r.errs = append(r.errs, msg)
	r.mu.Unlock()
}

func (r *recordingTB) Fatal(args ...any) {
	r.mu.Lock()
	r.failed = true
	msg := fmt.Sprint(args...)
	r.msg = msg
	r.errs = append(r.errs, msg)
	r.mu.Unlock()
	runtime.Goexit()
}

func (r *recordingTB) Fatalf(format string, args ...any) {
	r.mu.Lock()
	r.failed = true
	msg := fmt.Sprintf(format, args...)
	r.msg = msg
	r.errs = append(r.errs, msg)
	r.mu.Unlock()
	runtime.Goexit()
}

func (r *recordingTB) Failed() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.failed
}

func (r *recordingTB) Skip(args ...any) {
	r.mu.Lock()
	r.skipped = true
	r.msg = fmt.Sprint(args...)
	r.mu.Unlock()
	runtime.Goexit()
}

func (r *recordingTB) Skipf(format string, args ...any) {
	r.mu.Lock()
	r.skipped = true
	r.msg = fmt.Sprintf(format, args...)
	r.mu.Unlock()
	runtime.Goexit()
}

func (r *recordingTB) SkipNow() {
	r.mu.Lock()
	r.skipped = true
	r.mu.Unlock()
	runtime.Goexit()
}

func (r *recordingTB) Skipped() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.skipped
}

func runSpec(t *testing.T, fn func(tb testing.TB)) *recordingTB {
	t.Helper()
	rec := &recordingTB{TB: t}
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn(rec)
	}()
	<-done
	rec.runCleanups()
	return rec
}

func expectSpecFatal(t *testing.T, fn func(tb testing.TB)) {
	t.Helper()
	rec := runSpec(t, fn)
	if !rec.failed {
		t.Fatal("expected spectest assertion to call Fatal/Fatalf, but it passed")
	}
}

func decideEventsAndError(_ orderState, _ placeOrder) ([]any, error) {
	return []any{orderPlaced{CustomerID: "cust-1", Currency: "EUR"}}, errOrderAlreadyPlaced
}

func TestSpec_AssertionFailuresAndGuards(t *testing.T) {
	t.Parallel()

	t.Run("nil TB panics", func(t *testing.T) {
		t.Parallel()
		defer func() {
			if recover() == nil {
				t.Fatal("expected For(nil, ...) to panic")
			}
		}()
		spectest.For(nil, initialOrder, evolveOrder)
	})

	cases := []struct {
		name string
		run  func(tb testing.TB)
	}{
		{
			name: "nil initial fails",
			run:  func(tb testing.TB) { spectest.For[orderState, any](tb, nil, evolveOrder) },
		},
		{
			name: "nil evolve fails",
			run:  func(tb testing.TB) { spectest.For[orderState, any](tb, initialOrder, nil) },
		},
		{
			name: "nil decide fails",
			run: func(tb testing.TB) {
				spectest.For(tb, initialOrder, evolveOrder).When("ord-1", placeOrder{}, nil)
			},
		},
		{
			name: "Then fails when decide returns error",
			run: func(tb testing.TB) {
				spectest.For(tb, initialOrder, evolveOrder).
					When("ord-1", confirmOrder{}, decideConfirmOrder).
					Then(orderConfirmed{})
			},
		},
		{
			name: "Then fails when events differ",
			run: func(tb testing.TB) {
				spectest.For(tb, initialOrder, evolveOrder).
					When("ord-1", placeOrder{CustomerID: "c-1", Currency: "USD"}, decidePlaceOrder).
					Then(orderPlaced{CustomerID: "other", Currency: "USD"})
			},
		},
		{
			name: "Then() empty fails when events were emitted",
			run: func(tb testing.TB) {
				spectest.For(tb, initialOrder, evolveOrder).
					When("ord-1", placeOrder{CustomerID: "c-1", Currency: "USD"}, decidePlaceOrder).
					Then()
			},
		},
		{
			name: "ThenNoEvents fails on error",
			run: func(tb testing.TB) {
				spectest.For(tb, initialOrder, evolveOrder).
					When("ord-1", confirmOrder{}, decideConfirmOrder).
					ThenNoEvents()
			},
		},
		{
			name: "ThenNoEvents fails when event emitted",
			run: func(tb testing.TB) {
				spectest.For(tb, initialOrder, evolveOrder).
					When("ord-1", placeOrder{CustomerID: "c-1", Currency: "USD"}, decidePlaceOrder).
					ThenNoEvents()
			},
		},
		{
			name: "ThenState fails on error or nil check",
			run: func(tb testing.TB) {
				spectest.For(tb, initialOrder, evolveOrder).
					When("ord-1", confirmOrder{}, decideConfirmOrder).
					ThenState(func(orderState) {})
			},
		},
		{
			name: "ThenState nil check fails",
			run: func(tb testing.TB) {
				spectest.For(tb, initialOrder, evolveOrder).
					When("ord-1", placeOrder{}, decidePlaceOrder).
					ThenState(nil)
			},
		},
		{
			name: "ThenError fails on success",
			run: func(tb testing.TB) {
				spectest.For(tb, initialOrder, evolveOrder).
					When("ord-1", placeOrder{}, decidePlaceOrder).
					ThenError()
			},
		},
		{
			name: "ThenErrorIs fails on success or wrong error",
			run: func(tb testing.TB) {
				spectest.For(tb, initialOrder, evolveOrder).
					When("ord-1", confirmOrder{}, decideConfirmOrder).
					ThenErrorIs(errOrderAlreadyPlaced)
			},
		},
		{
			name: "ThenErrorIs fails on success",
			run: func(tb testing.TB) {
				spectest.For(tb, initialOrder, evolveOrder).
					When("ord-1", placeOrder{}, decidePlaceOrder).
					ThenErrorIs(errOrderNotFound)
			},
		},
		{
			name: "ThenErrorCheck fails on success or nil func",
			run: func(tb testing.TB) {
				spectest.For(tb, initialOrder, evolveOrder).
					When("ord-1", confirmOrder{}, decideConfirmOrder).
					ThenErrorCheck(nil)
			},
		},
		{
			name: "ThenErrorCheck fails on success",
			run: func(tb testing.TB) {
				spectest.For(tb, initialOrder, evolveOrder).
					When("ord-1", placeOrder{}, decidePlaceOrder).
					ThenErrorCheck(func(error) {})
			},
		},
		{
			name: "ThenError fails when events emitted alongside error",
			run: func(tb testing.TB) {
				spectest.For(tb, initialOrder, evolveOrder).
					When("ord-1", placeOrder{}, decideEventsAndError).
					ThenError()
			},
		},
		{
			name: "ThenErrorIs fails when events emitted alongside error",
			run: func(tb testing.TB) {
				spectest.For(tb, initialOrder, evolveOrder).
					When("ord-1", placeOrder{}, decideEventsAndError).
					ThenErrorIs(errOrderAlreadyPlaced)
			},
		},
		{
			name: "ThenErrorCheck fails when events emitted alongside error",
			run: func(tb testing.TB) {
				spectest.For(tb, initialOrder, evolveOrder).
					When("ord-1", placeOrder{}, decideEventsAndError).
					ThenErrorCheck(func(error) {})
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			expectSpecFatal(t, tc.run)
		})
	}
}

func TestSpec_BlankStreamIDRejected(t *testing.T) {
	t.Parallel()

	streamIDs := []struct {
		name string
		id   string
	}{
		{name: "empty", id: ""},
		{name: "whitespace", id: "   \t\n"},
	}

	for _, tc := range streamIDs {
		for _, viaGiven := range []bool{false, true} {
			mode := "Spec.When"
			if viaGiven {
				mode = "GivenSpec.When"
			}
			t.Run(mode+"/"+tc.name, func(t *testing.T) {
				t.Parallel()
				var calledInitial, calledEvolve, calledDecide bool
				rec := runSpec(t, func(tb testing.TB) {
					spec := spectest.For(tb,
						func(id string) orderState {
							calledInitial = true
							return initialOrder(id)
						},
						func(s orderState, e any) orderState {
							calledEvolve = true
							return evolveOrder(s, e)
						},
					)
					decide := func(s orderState, cmd placeOrder) ([]any, error) {
						calledDecide = true
						return decidePlaceOrder(s, cmd)
					}
					if viaGiven {
						spec.Given(orderPlaced{CustomerID: "cust-1", Currency: "EUR"}).
							When(tc.id, placeOrder{}, decide)
						return
					}
					spec.When(tc.id, placeOrder{}, decide)
				})

				if !rec.failed {
					t.Fatalf("expected %s(%q) to fail", mode, tc.id)
				}
				if !strings.Contains(rec.msg, "streamID") {
					t.Fatalf("expected streamID error message, got: %q", rec.msg)
				}
				if len(rec.errs) != 1 {
					t.Fatalf("expected exactly one failure (no cleanup error), got %d: %v", len(rec.errs), rec.errs)
				}
				if len(rec.cleanups) != 0 {
					t.Fatalf("expected no remaining cleanups, got %d", len(rec.cleanups))
				}
				if calledInitial || calledEvolve || calledDecide {
					t.Fatalf("expected callbacks not to run (initial=%v, evolve=%v, decide=%v)", calledInitial, calledEvolve, calledDecide)
				}
			})
		}
	}
}

func TestSpec_ErrorWithEmptySliceAllowed(t *testing.T) {
	t.Parallel()

	decideEmptySliceErr := func(_ orderState, _ placeOrder) ([]any, error) {
		return []any{}, errOrderAlreadyPlaced
	}

	spec := spectest.For(t, initialOrder, evolveOrder)
	spec.When("ord-1", placeOrder{}, decideEmptySliceErr).
		ThenError().
		ThenErrorIs(errOrderAlreadyPlaced).
		ThenErrorCheck(func(err error) {
			if !errors.Is(err, errOrderAlreadyPlaced) {
				t.Fatalf("unexpected error: %v", err)
			}
		})
}

func TestSpec_UnassertedOutcomeCleanup(t *testing.T) {
	t.Parallel()

	t.Run("Spec.When unasserted fails at cleanup with file:line", func(t *testing.T) {
		t.Parallel()
		var expectedLoc string
		rec := runSpec(t, func(tb testing.TB) {
			spec := spectest.For(tb, initialOrder, evolveOrder)
			_, _, line, _ := runtime.Caller(0)
			expectedLoc = fmt.Sprintf("spec_test.go:%d", line+2)
			spec.When("ord-1", placeOrder{CustomerID: "cust-1", Currency: "EUR"}, decidePlaceOrder)
		})

		if !rec.failed {
			t.Fatal("expected unasserted Spec.When outcome to fail during cleanup")
		}
		if !strings.Contains(rec.msg, expectedLoc) {
			t.Fatalf("expected cleanup error to include caller %q, got: %q", expectedLoc, rec.msg)
		}
	})

	t.Run("GivenSpec.When unasserted fails at cleanup with file:line", func(t *testing.T) {
		t.Parallel()
		var expectedLoc string
		rec := runSpec(t, func(tb testing.TB) {
			spec := spectest.For(tb, initialOrder, evolveOrder)
			_, _, line, _ := runtime.Caller(0)
			expectedLoc = fmt.Sprintf("spec_test.go:%d", line+3)
			spec.Given(orderPlaced{CustomerID: "cust-1", Currency: "EUR"}).
				When("ord-1", confirmOrder{}, decideConfirmOrder)
		})

		if !rec.failed {
			t.Fatal("expected unasserted GivenSpec.When outcome to fail during cleanup")
		}
		if !strings.Contains(rec.msg, expectedLoc) {
			t.Fatalf("expected cleanup error to include caller %q, got: %q", expectedLoc, rec.msg)
		}
	})

	t.Run("ThenState only satisfies assertion", func(t *testing.T) {
		t.Parallel()
		rec := runSpec(t, func(tb testing.TB) {
			spectest.For(tb, initialOrder, evolveOrder).
				When("ord-1", placeOrder{CustomerID: "cust-1", Currency: "EUR"}, decidePlaceOrder).
				ThenState(func(s orderState) {
					if !s.Placed {
						tb.Fatal("expected placed state")
					}
				})
		})

		if rec.failed {
			t.Fatalf("expected ThenState-only spec to pass cleanup, got: %v", rec.errs)
		}
	})

	t.Run("t.Fatal before Then suppresses spurious cleanup failure", func(t *testing.T) {
		t.Parallel()
		rec := runSpec(t, func(tb testing.TB) {
			spectest.For(tb, initialOrder, evolveOrder).
				When("ord-1", placeOrder{CustomerID: "cust-1", Currency: "EUR"}, decidePlaceOrder)
			tb.Fatal("aborted early")
		})

		if !rec.failed {
			t.Fatal("expected test to remain failed")
		}
		if len(rec.errs) != 1 || rec.errs[0] != "aborted early" {
			t.Fatalf("expected only original Fatal error, got: %v", rec.errs)
		}
	})

	skipCases := []struct {
		name string
		skip func(tb testing.TB)
	}{
		{name: "Skip", skip: func(tb testing.TB) { tb.Skip("skipping") }},
		{name: "Skipf", skip: func(tb testing.TB) { tb.Skipf("skipping %d", 1) }},
		{name: "SkipNow", skip: func(tb testing.TB) { tb.SkipNow() }},
	}
	for _, sc := range skipCases {
		t.Run("t."+sc.name+" before Then suppresses spurious cleanup failure", func(t *testing.T) {
			t.Parallel()
			rec := runSpec(t, func(tb testing.TB) {
				spectest.For(tb, initialOrder, evolveOrder).
					When("ord-1", placeOrder{CustomerID: "cust-1", Currency: "EUR"}, decidePlaceOrder)
				sc.skip(tb)
			})

			if !rec.skipped {
				t.Fatal("expected test to be marked skipped")
			}
			if rec.failed {
				t.Fatalf("expected skipped test not to fail at cleanup, got: %v", rec.errs)
			}
		})
	}
}
