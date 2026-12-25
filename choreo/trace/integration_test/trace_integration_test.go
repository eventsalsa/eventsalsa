//go:build integration

package integration_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/testcontainers/testcontainers-go/modules/postgres"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/choreo/diff"
	"eventsalsa.dev/choreo/trace"
	"eventsalsa.dev/choreo/viewer"
	"eventsalsa.dev/consumer"
	consumermigrations "eventsalsa.dev/consumer/migrations"
	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/persistence"
	cqrspostgres "eventsalsa.dev/cqrs/persistence/postgres"
	"eventsalsa.dev/store"
	storemigrations "eventsalsa.dev/store/migrations"
	storepostgres "eventsalsa.dev/store/postgres"
)

type (
	orderState   struct{ Placed, Confirmed bool }
	orderPlaced  struct{ OrderID string }
	orderConfirm struct{ OrderID string }
	placeCmd     struct{ OrderID string }
	confirmCmd   struct{ OrderID string }
)

func TestPostgresEndToEnd_InlineProjectionAndAsyncPolicyTracing(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	pgContainer, err := postgres.Run(ctx,
		"postgres:17-alpine",
		postgres.WithDatabase("choreo_trace_test"),
		postgres.WithUsername("postgres"),
		postgres.WithPassword("postgres"),
		postgres.BasicWaitStrategies(),
	)
	if err != nil {
		t.Fatalf("start postgres container: %v", err)
	}
	defer func() {
		if termErr := pgContainer.Terminate(context.Background()); termErr != nil {
			t.Logf("terminate postgres container: %v", termErr)
		}
	}()

	dsn, err := pgContainer.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatalf("postgres dsn: %v", err)
	}
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("pgxpool.New: %v", err)
	}
	defer pool.Close()

	storeDDL, err := storemigrations.SQL(&storemigrations.Config{})
	if err != nil {
		t.Fatalf("storemigrations.SQL: %v", err)
	}
	if _, execErr := pool.Exec(ctx, storeDDL); execErr != nil {
		t.Fatalf("apply store DDL: %v", execErr)
	}

	migDir := t.TempDir()
	consCfg := consumermigrations.DefaultConfig()
	consCfg.OutputFolder = migDir
	consCfg.OutputFilename = "001_consumer.sql"
	if genErr := consumermigrations.GeneratePostgres(&consCfg); genErr != nil {
		t.Fatalf("GeneratePostgres consumer: %v", genErr)
	}
	consDDL, err := os.ReadFile(filepath.Join(migDir, consCfg.OutputFilename))
	if err != nil {
		t.Fatalf("read consumer DDL: %v", err)
	}
	if _, execErr := pool.Exec(ctx, string(consDDL)); execErr != nil {
		t.Fatalf("apply consumer DDL: %v", execErr)
	}
	if _, execErr := pool.Exec(ctx, `CREATE TABLE IF NOT EXISTS order_views (order_id TEXT PRIMARY KEY, status TEXT NOT NULL)`); execErr != nil {
		t.Fatalf("create order_views: %v", execErr)
	}

	rec, err := choreo.NewRecorder()
	if err != nil {
		t.Fatalf("NewRecorder: %v", err)
	}
	rawStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
	tracedStore := trace.WrapEventStore(rec, "ordering", rawStore)

	codec, err := cqrspostgres.NewEventMapCodec(
		func(ev any) (string, int, []byte, error) {
			switch e := ev.(type) {
			case orderPlaced:
				return "OrderPlaced", 1, []byte(fmt.Sprintf(`{"orderId":%q}`, e.OrderID)), nil
			case orderConfirm:
				return "OrderConfirmed", 1, []byte(fmt.Sprintf(`{"orderId":%q}`, e.OrderID)), nil
			default:
				return "", 0, nil, fmt.Errorf("unknown event %T", ev)
			}
		},
		func(pe store.PersistedEvent) (any, error) {
			switch pe.EventType {
			case "OrderPlaced":
				return orderPlaced{OrderID: pe.StreamID}, nil
			case "OrderConfirmed":
				return orderConfirm{OrderID: pe.StreamID}, nil
			default:
				return nil, fmt.Errorf("unknown persisted %s", pe.EventType)
			}
		},
	)
	if err != nil {
		t.Fatalf("NewEventMapCodec: %v", err)
	}

	inlineProj, err := trace.WrapInlineProjection(rec, "ordering", "order_views", cqrspostgres.ProjectionFunc(
		func(ctx context.Context, tx pgx.Tx, pe store.PersistedEvent) error {
			status := "PLACED"
			if pe.EventType == "OrderConfirmed" {
				status = "CONFIRMED"
			}
			_, exErr := tx.Exec(ctx, `
				INSERT INTO order_views (order_id, status) VALUES ($1, $2)
				ON CONFLICT (order_id) DO UPDATE SET status = EXCLUDED.status
			`, pe.StreamID, status)
			return exErr
		},
	), trace.WithProjectionName("order_views"))
	if err != nil {
		t.Fatalf("WrapInlineProjection: %v", err)
	}

	repo, err := cqrspostgres.NewEventRepository(cqrspostgres.EventRepositoryConfig[any]{
		DB:          pool,
		EventStore:  tracedStore,
		Codec:       codec,
		StreamType:  "Order",
		Projections: []cqrspostgres.Projection{inlineProj},
	})
	if err != nil {
		t.Fatalf("NewEventRepository: %v", err)
	}

	adapter := persistence.FromEventRepository(repo, persistence.Decider[orderState, any]{
		Initial: func(string) orderState { return orderState{} },
		Evolve: func(s orderState, ev any) orderState {
			switch ev.(type) {
			case orderPlaced:
				s.Placed = true
			case orderConfirm:
				s.Confirmed = true
			}
			return s
		},
	})

	obsMW, err := command.ObservabilityMiddleware()
	if err != nil {
		t.Fatalf("ObservabilityMiddleware: %v", err)
	}
	traceMW, err := trace.CommandMiddleware(rec, "ordering")
	if err != nil {
		t.Fatalf("CommandMiddleware: %v", err)
	}
	bus, err := command.NewBus(
		command.WithMiddleware(
			obsMW,
			traceMW,
		),
	)
	if err != nil {
		t.Fatalf("NewBus: %v", err)
	}

	command.MustRegister(bus, persistence.MustNewCommandHandler(adapter, func(c placeCmd) string { return c.OrderID },
		func(s orderState, c placeCmd) ([]any, error) {
			if s.Placed {
				return nil, command.Reject(fmt.Errorf("already placed"))
			}
			return []any{orderPlaced(c)}, nil
		},
	))
	command.MustRegister(bus, persistence.MustNewCommandHandler(adapter, func(c confirmCmd) string { return c.OrderID },
		func(s orderState, c confirmCmd) ([]any, error) {
			if s.Confirmed {
				return nil, nil
			}
			return []any{orderConfirm(c)}, nil
		},
	))

	doneCh := make(chan string, 1)
	reg := consumer.NewRegistry()
	confirmPolicy, err := trace.WrapReactor(rec, "ordering", &confirmOnPlacedReactor{
		dispatch: bus.Dispatch,
		doneCh:   doneCh,
	}, trace.WithPolicyName("AutoConfirmPolicy"))
	if err != nil {
		t.Fatalf("WrapReactor: %v", err)
	}
	if addErr := reg.Add(confirmPolicy, consumer.OnEventTypes("OrderPlaced"), consumer.WithMaxRetries(2)); addErr != nil {
		t.Fatalf("Registry.Add policy reactor: %v", addErr)
	}

	daemon, err := consumer.New(
		pool,
		rawStore,
		reg,
		consumer.WithPollInterval(25*time.Millisecond),
		consumer.WithDispatcherInterval(25*time.Millisecond),
		consumer.WithRebalanceInterval(50*time.Millisecond),
	)
	if err != nil {
		t.Fatalf("consumer.New: %v", err)
	}
	daemonCtx, stopDaemon := context.WithCancel(ctx)
	defer stopDaemon()
	go func() {
		if dErr := daemon.Start(daemonCtx); dErr != nil && !errors.Is(dErr, context.Canceled) {
			t.Logf("daemon.Start: %v", dErr)
		}
	}()
	if readyErr := daemon.WaitReady(ctx); readyErr != nil {
		t.Fatalf("daemon.WaitReady: %v", readyErr)
	}

	orderID := "ord-" + uuid.New().String()[:8]
	flowCtx := choreo.WithFlowKey(ctx, "happy-confirm")
	if dErr := bus.Dispatch(flowCtx, placeCmd{OrderID: orderID}); dErr != nil {
		t.Fatalf("Dispatch placeCmd: %v", dErr)
	}

	select {
	case got := <-doneCh:
		if got != orderID {
			t.Fatalf("confirmed %s, want %s", got, orderID)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for async ConfirmOrder reactor")
	}

	var status string
	if scanErr := pool.QueryRow(ctx, `SELECT status FROM order_views WHERE order_id = $1`, orderID).Scan(&status); scanErr != nil {
		t.Fatalf("query order_views: %v", scanErr)
	}
	if status != "CONFIRMED" {
		t.Fatalf("order_views status = %q, want CONFIRMED", status)
	}

	stopDaemon()

	snap, err := rec.Compile()
	if err != nil {
		t.Fatalf("rec.Compile: %v", err)
	}
	wantNames := map[string]bool{
		"placeCmd":          false,
		"OrderPlaced":       false,
		"AutoConfirmPolicy": false,
		"confirmCmd":        false,
		"OrderConfirmed":    false,
		"order_views":       false,
	}
	for _, n := range snap.Nodes {
		if _, ok := wantNames[n.Name]; ok {
			wantNames[n.Name] = true
		}
		if n.Name == "AutoConfirmPolicy" && n.Kind != choreo.KindPolicy {
			t.Fatalf("AutoConfirmPolicy Kind = %q, want %q", n.Kind, choreo.KindPolicy)
		}
		if n.Name == "order_views" && (n.Kind != choreo.KindProjection || n.Delivery != choreo.DeliveryInline) {
			t.Fatalf("order_views = %+v, want projection with delivery=inline", n)
		}
	}
	for name, seen := range wantNames {
		if !seen {
			t.Fatalf("expected node %q in compiled snapshot; got %+v", name, snap.Nodes)
		}
	}

	d, err := diff.Compare(snap, snap, diff.WithRefs("main", "feat/choreo"))
	if err != nil {
		t.Fatalf("diff.Compare: %v", err)
	}
	htmlBytes, err := viewer.RenderSnapshot(snap, viewer.Options{BundleAssets: true})
	if err != nil || len(htmlBytes) == 0 || d.Summary.TouchedFlows != 0 {
		t.Fatalf("viewer/diff verification failed: len=%d err=%v diff=%+v", len(htmlBytes), err, d.Summary)
	}
}

type confirmOnPlacedReactor struct {
	dispatch func(context.Context, any) error
	doneCh   chan<- string
}

func (*confirmOnPlacedReactor) Name() string { return "AutoConfirmReactor" }

//nolint:gocritic // interface method signature requires value store.PersistedEvent
func (r *confirmOnPlacedReactor) React(ctx context.Context, pe store.PersistedEvent) error {
	execCtx, err := cqrspostgres.ContextWithEventCausation(ctx, pe)
	if err != nil {
		return err
	}
	if err := r.dispatch(execCtx, confirmCmd{OrderID: pe.StreamID}); err != nil {
		return err
	}
	select {
	case r.doneCh <- pe.StreamID:
	default:
	}
	return nil
}
