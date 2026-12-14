//go:build integration

package integration_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"

	"eventsalsa.dev/store"
	storepostgres "eventsalsa.dev/store/postgres"

	consumerpkg "eventsalsa.dev/consumer"
	consumerfailure "eventsalsa.dev/consumer/failure"
)

func TestFailurePolicy_RetryableFailureIsNotFatal(t *testing.T) {
	controlDB := openTestDB(t)
	defer controlDB.Close()
	setupSchema(t, controlDB)
	defer cleanupTables(t, controlDB)

	eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
	appended := appendTestEvents(t, controlDB, eventStore, 1, "Product")
	failingPos := appended[0].GlobalPosition
	latest := cursorOf(appended)

	projection := &scriptedDetachedProjection{name: "retryable-policy", entered: make(chan struct{}, 64)}
	projection.failAt(failingPos, -1, consumerfailure.Retryable(errors.New("search index unavailable")))
	observer := &testIntegrationObserver{}

	registry := consumerpkg.NewRegistry()
	// FailFast would be fatal for unclassified errors; the sentinel must win.
	if err := registry.AddDetachedProjection(projection, consumerpkg.WithFailurePolicy(consumerpkg.FailurePolicyFailFast)); err != nil {
		t.Fatalf("register projection: %v", err)
	}

	options := append(defaultConsumerOptions(), consumerpkg.WithObserver(observer))
	harness := startTestConsumerFromRegistry(t, "consumer-1", registry, 8, options...)

	waitForErr(t, defaultWaitTimeout, func() error {
		if len(observer.Degraded()) < 2 {
			return errors.New("no degradation reported yet")
		}
		return nil
	})

	select {
	case <-harness.done:
		t.Fatalf("daemon exited on a retryable failure: %v", harness.result)
	default:
	}

	projection.failAt(failingPos, 0, nil)

	waitForErr(t, defaultWaitTimeout, func() error {
		if checkpoint := getCheckpoint(t, controlDB, projection.Name()); checkpoint != latest {
			return fmt.Errorf("checkpoint=%+v want %+v after recovery", checkpoint, latest)
		}
		return nil
	})

	harness.stop(t)
}

func TestFailurePolicy_PermanentStopsProjectionButKeepsDaemonAlive(t *testing.T) {
	controlDB := openTestDB(t)
	defer controlDB.Close()
	setupSchema(t, controlDB)
	defer cleanupTables(t, controlDB)

	eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())

	poisoned := &scriptedDetachedProjection{name: "permanent-policy", entered: make(chan struct{}, 64)}
	poisoned.failEveryEvent(consumerfailure.Permanent(errors.New("schema mismatch")))
	healthy := newTestProjection("healthy-policy", "consumer-1", []string{"Order"})

	registry := consumerpkg.NewRegistry()
	if err := registry.AddDetachedProjection(poisoned, consumerpkg.OnStreamTypes("Order")); err != nil {
		t.Fatalf("register poisoned projection: %v", err)
	}
	if err := registry.AddTxProjection(healthy, consumerpkg.OnStreamTypes("Order")); err != nil {
		t.Fatalf("register healthy projection: %v", err)
	}

	harness := startTestConsumerFromRegistry(t, "consumer-1", registry, 8, defaultConsumerOptions()...)

	first := appendTestEvents(t, controlDB, eventStore, 2, "Order")

	waitForErr(t, defaultWaitTimeout, func() error {
		if poisoned.Attempts() == 0 {
			return errors.New("poisoned projection was not attempted yet")
		}
		if rows := getHandledRows(t, controlDB, healthy.Name()); len(rows) != len(first) {
			return fmt.Errorf("healthy projection handled %d rows, want %d", len(rows), len(first))
		}
		return nil
	})

	attemptsAfterStop := poisoned.Attempts()

	second := appendTestEvents(t, controlDB, eventStore, 2, "Order")
	total := len(first) + len(second)

	waitForErr(t, defaultWaitTimeout, func() error {
		if rows := getHandledRows(t, controlDB, healthy.Name()); len(rows) != total {
			return fmt.Errorf("healthy projection handled %d rows, want %d", len(rows), total)
		}
		return nil
	})

	select {
	case <-harness.done:
		t.Fatalf("daemon exited when a single projection stopped: %v", harness.result)
	default:
	}

	if attempts := poisoned.Attempts(); attempts != attemptsAfterStop {
		t.Fatalf("poisoned projection was restarted (attempts %d -> %d), want it to stay stopped", attemptsAfterStop, attempts)
	}

	harness.stop(t)
}

func TestFailurePolicy_PoisonHandlerSkipsBatchAndAdvancesCheckpoint(t *testing.T) {
	controlDB := openTestDB(t)
	defer controlDB.Close()
	setupSchema(t, controlDB)
	defer cleanupTables(t, controlDB)

	eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
	appended := appendTestEvents(t, controlDB, eventStore, 3, "Product")
	latest := cursorOf(appended)

	projection := &scriptedDetachedProjection{name: "poison-policy", entered: make(chan struct{}, 64)}
	projection.failAt(appended[1].GlobalPosition, -1, consumerfailure.Permanent(errors.New("malformed document")))

	var mu sync.Mutex
	var recorded [][]store.PersistedEvent
	poison := func(_ context.Context, _ string, events []store.PersistedEvent, _ error) error {
		mu.Lock()
		defer mu.Unlock()
		recorded = append(recorded, append([]store.PersistedEvent(nil), events...))
		return nil
	}

	observer := &testIntegrationObserver{}
	registry := consumerpkg.NewRegistry()
	if err := registry.AddDetachedProjection(projection, consumerpkg.WithPoisonHandler(poison)); err != nil {
		t.Fatalf("register projection: %v", err)
	}

	options := append(defaultConsumerOptions(), consumerpkg.WithObserver(observer))
	harness := startTestConsumerFromRegistry(t, "consumer-1", registry, 8, options...)

	waitForErr(t, defaultWaitTimeout, func() error {
		mu.Lock()
		calls := len(recorded)
		mu.Unlock()
		if calls == 0 {
			return errors.New("poison handler was not called yet")
		}
		if len(observer.PoisonSkipped()) == 0 {
			return errors.New("no poison skip observed yet")
		}
		if checkpoint := getCheckpoint(t, controlDB, projection.Name()); checkpoint != latest {
			return fmt.Errorf("checkpoint=%+v want %+v after the skip", checkpoint, latest)
		}
		return nil
	})

	mu.Lock()
	batchSize := len(recorded[0])
	mu.Unlock()
	if batchSize != len(appended) {
		t.Fatalf("poison handler received %d events, want the whole %d-event batch", batchSize, len(appended))
	}

	// The projection must continue after the skip.
	more := appendTestEvents(t, controlDB, eventStore, 1, "Product")
	finalLatest := cursorOf(more)

	waitForErr(t, defaultWaitTimeout, func() error {
		if checkpoint := getCheckpoint(t, controlDB, projection.Name()); checkpoint != finalLatest {
			return fmt.Errorf("checkpoint=%+v want %+v after continuing past the poison batch", checkpoint, finalLatest)
		}
		return nil
	})

	harness.stop(t)
}

type scriptedReactor struct {
	core *scriptedDetachedProjection
}

func (r *scriptedReactor) Name() string {
	return r.core.Name()
}

//nolint:gocritic // hugeParam: implements consumerpkg.Reactor contract
func (r *scriptedReactor) React(ctx context.Context, event store.PersistedEvent) error {
	return r.core.Handle(ctx, event)
}

func TestFailurePolicy_ReactorPartialCommitAndBoundedRetryEscalatesToPoison(t *testing.T) {
	controlDB := openTestDB(t)
	defer controlDB.Close()
	setupSchema(t, controlDB)
	defer cleanupTables(t, controlDB)

	eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
	appended := appendTestEvents(t, controlDB, eventStore, 4, "Order")
	e0, e1, e2, e3 := appended[0], appended[1], appended[2], appended[3]
	latest := cursorOf(appended)

	core := &scriptedDetachedProjection{name: "reactor-bounded-poison", entered: make(chan struct{}, 64)}
	core.failAt(e2.GlobalPosition, -1, consumerfailure.Retryable(errors.New("webhook 503")))
	reactor := &scriptedReactor{core: core}
	sibling := newTestProjection("healthy-sibling", "consumer-1", []string{"Order"})

	var mu sync.Mutex
	var recorded [][]store.PersistedEvent
	poison := func(_ context.Context, _ string, events []store.PersistedEvent, _ error) error {
		mu.Lock()
		defer mu.Unlock()
		recorded = append(recorded, append([]store.PersistedEvent(nil), events...))
		return nil
	}

	observer := &testIntegrationObserver{}
	registry := consumerpkg.NewRegistry()
	if err := registry.AddReactor(
		reactor,
		consumerpkg.WithStartFromBeginning(),
		consumerpkg.WithMaxRetries(3),
		consumerpkg.WithPoisonHandler(poison),
	); err != nil {
		t.Fatalf("register reactor: %v", err)
	}
	if err := registry.AddTxProjection(sibling); err != nil {
		t.Fatalf("register sibling: %v", err)
	}

	options := append(defaultConsumerOptions(), consumerpkg.WithObserver(observer))
	harness := startTestConsumerFromRegistry(t, "consumer-1", registry, 8, options...)

	waitForErr(t, defaultWaitTimeout, func() error {
		mu.Lock()
		calls := len(recorded)
		mu.Unlock()
		if calls == 0 {
			return errors.New("poison handler not invoked yet")
		}
		if cp := getCheckpoint(t, controlDB, reactor.Name()); cp != latest {
			return fmt.Errorf("reactor checkpoint=%+v want %+v", cp, latest)
		}
		if rows := getHandledRows(t, controlDB, sibling.Name()); len(rows) != len(appended) {
			return fmt.Errorf("sibling handled %d rows, want %d", len(rows), len(appended))
		}
		return nil
	})

	mu.Lock()
	defer mu.Unlock()
	if len(recorded) != 1 || len(recorded[0]) != 1 || recorded[0][0].GlobalPosition != e2.GlobalPosition {
		t.Fatalf("poison handler recorded = %+v, want single isolated event pos %d", recorded, e2.GlobalPosition)
	}

	if got := core.attemptsFor(e0.GlobalPosition); got != 1 {
		t.Fatalf("e0 attempts = %d, want 1 (prefix checkpoint must prevent replay)", got)
	}
	if got := core.attemptsFor(e1.GlobalPosition); got != 1 {
		t.Fatalf("e1 attempts = %d, want 1 (prefix checkpoint must prevent replay)", got)
	}
	if got := core.attemptsFor(e2.GlobalPosition); got != 4 {
		t.Fatalf("e2 attempts = %d, want 4 (1 initial + 3 retries)", got)
	}
	if got := core.attemptsFor(e3.GlobalPosition); got != 1 {
		t.Fatalf("e3 attempts = %d, want 1", got)
	}

	poisonSkipped := observer.PoisonSkipped()
	if len(poisonSkipped) != 1 || !poisonSkipped[0].IsReactor || poisonSkipped[0].EventCount != 1 || poisonSkipped[0].TargetPosition != e2.GlobalPosition {
		t.Fatalf("poisonSkipped = %+v, want IsReactor=true EventCount=1 TargetPosition=%d", poisonSkipped, e2.GlobalPosition)
	}

	sawPartialPrefix := false
	for _, b := range observer.Batches() {
		if b.HandlerName == reactor.Name() && b.IsReactor && b.Error != nil && b.LastPosition == e1.GlobalPosition && b.EventsHandled == 2 {
			sawPartialPrefix = true
			break
		}
	}
	if !sawPartialPrefix {
		t.Fatalf("observer Batches() = %+v, expected partial prefix LastPosition=%d EventsHandled=2 IsReactor=true", observer.Batches(), e1.GlobalPosition)
	}

	degraded := observer.Degraded()
	if len(degraded) != 3 || !degraded[0].IsReactor || degraded[2].ConsecutiveFailures != 3 {
		t.Fatalf("degraded = %+v, want 3 reactor retry observations (consecutive 1..3)", degraded)
	}

	harness.stop(t)
}

func TestFailurePolicy_FilteredReactorPartialCommitAndLocalStopWithoutPoison(t *testing.T) {
	controlDB := openTestDB(t)
	defer controlDB.Close()
	setupSchema(t, controlDB)
	defer cleanupTables(t, controlDB)

	eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
	appended := appendTestEventBatches(t, controlDB, eventStore,
		testEventBatch{StreamType: "User", Count: 1},
		testEventBatch{StreamType: "Order", Count: 1},
		testEventBatch{StreamType: "User", Count: 1},
		testEventBatch{StreamType: "Order", Count: 2},
	)
	user0 := appended[0]
	order1 := appended[1]
	user2 := appended[2]
	order3 := appended[3]
	order4 := appended[4]

	core := &scriptedDetachedProjection{name: "filtered-reactor-stop", entered: make(chan struct{}, 64)}
	core.failAt(order3.GlobalPosition, -1, errors.New("downstream rejected"))
	reactor := &scriptedReactor{core: core}
	sibling := newTestProjection("sibling-order", "consumer-1", []string{"Order"})

	observer := &testIntegrationObserver{}
	registry := consumerpkg.NewRegistry()
	if err := registry.AddReactor(
		reactor,
		consumerpkg.WithStartFromBeginning(),
		consumerpkg.OnStreamTypes("Order"),
		consumerpkg.WithMaxRetries(2),
	); err != nil {
		t.Fatalf("register reactor: %v", err)
	}
	if err := registry.AddTxProjection(sibling, consumerpkg.OnStreamTypes("Order")); err != nil {
		t.Fatalf("register sibling: %v", err)
	}

	options := append(defaultConsumerOptions(), consumerpkg.WithObserver(observer))
	harness := startTestConsumerFromRegistry(t, "consumer-1", registry, 8, options...)

	waitForErr(t, defaultWaitTimeout, func() error {
		if core.attemptsFor(order3.GlobalPosition) < 3 {
			return errors.New("waiting for order3 initial + 2 retries")
		}
		if len(observer.Degraded()) < 3 {
			return errors.New("waiting for 3 degraded callbacks")
		}
		if rows := getHandledRows(t, controlDB, sibling.Name()); len(rows) != 3 {
			return fmt.Errorf("sibling handled %d order rows, want 3", len(rows))
		}
		return nil
	})

	// Append another Order event after exhaustion: sibling must keep running while stopped reactor stays stopped.
	trailing := appendTestEvents(t, controlDB, eventStore, 1, "Order")
	waitForErr(t, defaultWaitTimeout, func() error {
		if rows := getHandledRows(t, controlDB, sibling.Name()); len(rows) != 4 {
			return fmt.Errorf("sibling handled %d order rows, want 4", len(rows))
		}
		if cp := getCheckpoint(t, controlDB, sibling.Name()); cp != cursorOf(trailing) {
			return fmt.Errorf("sibling checkpoint=%+v want %+v", cp, cursorOf(trailing))
		}
		return nil
	})

	select {
	case <-harness.done:
		t.Fatalf("daemon exited when bounded reactor exhausted without poison: %v", harness.result)
	default:
	}

	if got := core.attemptsFor(user0.GlobalPosition); got != 0 {
		t.Fatalf("user0 attempts = %d, want 0 (filtered out)", got)
	}
	if got := core.attemptsFor(order1.GlobalPosition); got != 1 {
		t.Fatalf("order1 attempts = %d, want 1 (committed before order3)", got)
	}
	if got := core.attemptsFor(user2.GlobalPosition); got != 0 {
		t.Fatalf("user2 attempts = %d, want 0 (filtered out)", got)
	}
	if got := core.attemptsFor(order3.GlobalPosition); got != 3 {
		t.Fatalf("order3 attempts = %d, want 3 (1 initial + 2 retries)", got)
	}
	if got := core.attemptsFor(order4.GlobalPosition); got != 0 {
		t.Fatalf("order4 attempts = %d, want 0 (reactor stopped at order3)", got)
	}

	// Prefix checkpoint must advance through user2 (between order1 and order3) without passing order3.
	if cp := getCheckpoint(t, controlDB, reactor.Name()); cp != cursorOf([]store.PersistedEvent{user2}) {
		t.Fatalf("reactor checkpoint = %+v, want user2 cursor %+v", cp, cursorOf([]store.PersistedEvent{user2}))
	}

	harness.stop(t)
}

func TestFailurePolicy_DetachedProjectionOptInPartialBatchCommit(t *testing.T) {
	controlDB := openTestDB(t)
	defer controlDB.Close()
	setupSchema(t, controlDB)
	defer cleanupTables(t, controlDB)

	eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
	appended := appendTestEvents(t, controlDB, eventStore, 3, "Product")
	e0, e1, e2 := appended[0], appended[1], appended[2]
	latest := cursorOf(appended)

	proj := &scriptedDetachedProjection{name: "detached-optin-partial", entered: make(chan struct{}, 64)}
	proj.failAt(e1.GlobalPosition, -1, consumerfailure.Retryable(errors.New("rate limit")))

	var mu sync.Mutex
	var recorded [][]store.PersistedEvent
	poison := func(_ context.Context, _ string, events []store.PersistedEvent, _ error) error {
		mu.Lock()
		defer mu.Unlock()
		recorded = append(recorded, append([]store.PersistedEvent(nil), events...))
		return nil
	}

	observer := &testIntegrationObserver{}
	registry := consumerpkg.NewRegistry()
	if err := registry.AddDetachedProjection(
		proj,
		consumerpkg.WithPartialBatchCommit(),
		consumerpkg.WithMaxRetries(1),
		consumerpkg.WithPoisonHandler(poison),
	); err != nil {
		t.Fatalf("register projection: %v", err)
	}

	options := append(defaultConsumerOptions(), consumerpkg.WithObserver(observer))
	harness := startTestConsumerFromRegistry(t, "consumer-1", registry, 8, options...)

	waitForErr(t, defaultWaitTimeout, func() error {
		mu.Lock()
		calls := len(recorded)
		mu.Unlock()
		if calls == 0 {
			return errors.New("poison handler not invoked yet")
		}
		if cp := getCheckpoint(t, controlDB, proj.Name()); cp != latest {
			return fmt.Errorf("checkpoint=%+v want %+v", cp, latest)
		}
		return nil
	})

	mu.Lock()
	defer mu.Unlock()
	if len(recorded) != 1 || len(recorded[0]) != 1 || recorded[0][0].GlobalPosition != e1.GlobalPosition {
		t.Fatalf("poison handler recorded = %+v, want isolated event pos %d", recorded, e1.GlobalPosition)
	}
	if got := proj.attemptsFor(e0.GlobalPosition); got != 1 {
		t.Fatalf("e0 attempts = %d, want 1", got)
	}
	if got := proj.attemptsFor(e1.GlobalPosition); got != 2 {
		t.Fatalf("e1 attempts = %d, want 2 (1 initial + 1 retry)", got)
	}
	if got := proj.attemptsFor(e2.GlobalPosition); got != 1 {
		t.Fatalf("e2 attempts = %d, want 1", got)
	}
	poisonSkipped := observer.PoisonSkipped()
	if len(poisonSkipped) != 1 || poisonSkipped[0].IsReactor {
		t.Fatalf("poisonSkipped = %+v, want IsReactor=false for DetachedProjection", poisonSkipped)
	}

	harness.stop(t)
}
