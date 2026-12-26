//go:build integration

package commandoutbox_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"uuid"

	"github.com/ThreeDotsLabs/watermill"
	"github.com/ThreeDotsLabs/watermill/components/forwarder"
	"github.com/ThreeDotsLabs/watermill/message"
	"github.com/ThreeDotsLabs/watermill/message/router/middleware"
	"github.com/ThreeDotsLabs/watermill/pubsub/gochannel"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/testcontainers/testcontainers-go/modules/postgres"

	"eventsalsa.dev/consumer"
	"eventsalsa.dev/consumer/failure"
	"eventsalsa.dev/cqrs/command"
	commandoutbox "eventsalsa.dev/cqrs/examples/with-command-outbox"
	"eventsalsa.dev/cqrs/messaging"
	"eventsalsa.dev/encryption"
	"eventsalsa.dev/encryption/cipher/aesgcm"
	"eventsalsa.dev/encryption/envelope"
	"eventsalsa.dev/encryption/kek/local"
	encpostgres "eventsalsa.dev/encryption/postgres"
	encmigrations "eventsalsa.dev/encryption/postgres/migrations"
	"eventsalsa.dev/store"
	storemigrations "eventsalsa.dev/store/migrations"
	storepostgres "eventsalsa.dev/store/postgres"
)

const (
	testBC              = "orders"
	topicCmdA           = "commands.cmd_a"
	topicCmdB           = "commands.cmd_b"
	topicPlaceOrder     = "commands.place_order"
	topicSensitiveCmd   = "commands.store_patient_note"
	topicInternalEvent  = "orders.internal.order_updated"
	topicContractEvent  = "orders.integration.order_placed.v1"
	testWaitTimeout     = 15 * time.Second
	testPollInterval    = 15 * time.Millisecond
	testShutdownTimeout = 10 * time.Second
)

var (
	testPool     *pgxpool.Pool
	testExecPool *pgxpool.Pool
	testStore    *storepostgres.Store
	testEnv      *envelope.Envelope
	testKeyStore *encpostgres.Store
	testLogger   = watermill.NopLogger{}
	testSeq      atomic.Int64
)

func uniqueGroup(prefix string) string {
	return fmt.Sprintf("%s_%d", prefix, testSeq.Add(1))
}

func mustTerminatePG(ctx context.Context, pgC *postgres.PostgresContainer) {
	if termErr := pgC.Terminate(ctx); termErr != nil {
		fmt.Fprintf(os.Stderr, "terminate postgres container: %v\n", termErr)
	}
}

func TestMain(m *testing.M) {
	ctx := context.Background()
	pgC, err := postgres.Run(
		ctx,
		"postgres:17-alpine",
		postgres.WithDatabase("eventsalsa_outbox_it"),
		postgres.WithUsername("postgres"),
		postgres.WithPassword("postgres"),
		postgres.BasicWaitStrategies(),
	)
	if err != nil {
		fmt.Fprintf(os.Stderr, "start postgres container: %v\n", err)
		os.Exit(1)
	}

	connStr, err := pgC.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		mustTerminatePG(ctx, pgC)
		fmt.Fprintf(os.Stderr, "postgres connection string: %v\n", err)
		os.Exit(1)
	}

	testPool, err = pgxpool.New(ctx, connStr)
	if err != nil {
		mustTerminatePG(ctx, pgC)
		fmt.Fprintf(os.Stderr, "pgxpool.New: %v\n", err)
		os.Exit(1)
	}

	execCfg, err := pgxpool.ParseConfig(connStr)
	if err != nil {
		testPool.Close()
		mustTerminatePG(ctx, pgC)
		fmt.Fprintf(os.Stderr, "pgxpool.ParseConfig: %v\n", err)
		os.Exit(1)
	}
	// Verify Watermill TextMetadataSchema works cleanly under pgx.QueryExecModeExec!
	execCfg.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeExec
	testExecPool, err = pgxpool.NewWithConfig(ctx, execCfg)
	if err != nil {
		testPool.Close()
		mustTerminatePG(ctx, pgC)
		fmt.Fprintf(os.Stderr, "pgxpool.NewWithConfig(exec): %v\n", err)
		os.Exit(1)
	}

	if err = setupSchemas(ctx, testPool); err != nil {
		testExecPool.Close()
		testPool.Close()
		mustTerminatePG(ctx, pgC)
		fmt.Fprintf(os.Stderr, "setupSchemas: %v\n", err)
		os.Exit(1)
	}

	testStore = storepostgres.NewStore(storepostgres.NewStoreConfig(
		storepostgres.WithEventsTable("es_events"),
		storepostgres.WithStreamHeadsTable("es_stream_heads"),
		storepostgres.WithNotifyChannel("es_events_notify"),
	))

	kekBytes := make([]byte, 32)
	if _, err = rand.Read(kekBytes); err != nil {
		testExecPool.Close()
		testPool.Close()
		mustTerminatePG(ctx, pgC)
		fmt.Fprintf(os.Stderr, "generate KEK: %v\n", err)
		os.Exit(1)
	}
	kr, err := local.NewKeyringFromMap(map[string][]byte{"kek-v1": kekBytes}, "kek-v1")
	if err != nil {
		testExecPool.Close()
		testPool.Close()
		mustTerminatePG(ctx, pgC)
		fmt.Fprintf(os.Stderr, "NewKeyringFromMap: %v\n", err)
		os.Exit(1)
	}
	testEnv = envelope.New(kr, aesgcm.New())
	testKeyStore = encpostgres.NewStore(testEnv, encpostgres.DefaultConfig())

	code := m.Run()
	testExecPool.Close()
	testPool.Close()
	mustTerminatePG(ctx, pgC)
	os.Exit(code)
}

func setupSchemas(ctx context.Context, pool *pgxpool.Pool) error {
	if err := commandoutbox.EnsureOutboxSchema(ctx, pool); err != nil {
		return fmt.Errorf("outbox schema: %w", err)
	}

	storeDDL, err := storemigrations.SQL(&storemigrations.Config{
		EventsTable:      "es_events",
		StreamHeadsTable: "es_stream_heads",
	})
	if err != nil {
		return fmt.Errorf("store DDL: %w", err)
	}
	if _, err = pool.Exec(ctx, storeDDL); err != nil {
		return fmt.Errorf("apply store DDL: %w", err)
	}

	if _, err = pool.Exec(ctx, `CREATE SCHEMA IF NOT EXISTS infrastructure`); err != nil {
		return fmt.Errorf("create infrastructure schema: %w", err)
	}
	encDDL, err := encmigrations.SQL(encpostgres.DefaultConfig())
	if err != nil {
		return fmt.Errorf("encryption DDL: %w", err)
	}
	if _, err = pool.Exec(ctx, encDDL); err != nil {
		return fmt.Errorf("apply encryption DDL: %w", err)
	}

	_, err = pool.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS consumer_instances (
			instance_id  UUID PRIMARY KEY,
			heartbeat_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
		);
		CREATE TABLE IF NOT EXISTS consumer_assignments (
			handler_name TEXT PRIMARY KEY,
			instance_id  UUID REFERENCES consumer_instances(instance_id) ON DELETE SET NULL,
			created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
		);
		CREATE TABLE IF NOT EXISTS consumer_checkpoints (
			handler_name        TEXT PRIMARY KEY,
			last_transaction_id xid8 NOT NULL DEFAULT '0',
			last_position       BIGINT NOT NULL DEFAULT 0,
			created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW()
		);
		CREATE TABLE IF NOT EXISTS consumer_leader_leases (
			lease_key  TEXT PRIMARY KEY,
			leader_id  UUID REFERENCES consumer_instances(instance_id) ON DELETE CASCADE,
			expires_at TIMESTAMPTZ NOT NULL,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		);
		CREATE TABLE IF NOT EXISTS orders_state (
			order_id TEXT PRIMARY KEY,
			status   TEXT NOT NULL
		);
		CREATE TABLE IF NOT EXISTS orders_projection (
			order_id TEXT PRIMARY KEY,
			status   TEXT NOT NULL
		);
	`)
	return err
}

// resetDB truncates outbox_offsets BEFORE outbox_messages to match canonical
// lock-order safety rules, then clears test event/consumer/state tables.
func resetDB(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	stmts := []string{
		`TRUNCATE TABLE outbox_offsets`,
		`TRUNCATE TABLE outbox_messages RESTART IDENTITY`,
		`TRUNCATE TABLE consumer_leader_leases, consumer_checkpoints, consumer_assignments, consumer_instances CASCADE`,
		`TRUNCATE TABLE es_events, es_stream_heads RESTART IDENTITY`,
		`TRUNCATE TABLE orders_state, orders_projection`,
		`TRUNCATE TABLE infrastructure.encryption_keys, infrastructure.encryption_keys_tombstones`,
	}
	for _, stmt := range stmts {
		if _, err := testPool.Exec(ctx, stmt); err != nil {
			t.Fatalf("resetDB %q: %v", stmt, err)
		}
	}
}

func waitFor(t *testing.T, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(testWaitTimeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out after %s waiting for %s", testWaitTimeout, desc)
}

func newInMemBroker(t *testing.T) *gochannel.GoChannel {
	t.Helper()
	return gochannel.NewGoChannel(gochannel.Config{
		OutputChannelBuffer:            128,
		Persistent:                     true,
		BlockPublishUntilSubscriberAck: false,
	}, testLogger)
}

func newForwarderRouter(t *testing.T) *message.Router {
	t.Helper()
	router, err := message.NewRouter(message.RouterConfig{}, testLogger)
	if err != nil {
		t.Fatalf("NewRouter(forwarder): %v", err)
	}
	return router
}

func newRouter(
	t *testing.T,
	poisonPub message.Publisher,
	maxRetries int,
	extraInnerMW ...message.HandlerMiddleware,
) *message.Router {
	t.Helper()
	router, err := message.NewRouter(message.RouterConfig{}, testLogger)
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}
	poisonMW, err := middleware.PoisonQueueWithFilter(
		poisonPub,
		commandoutbox.PoisonTopic,
		func(err error) bool { return err != nil },
	)
	if err != nil {
		t.Fatalf("PoisonQueueWithFilter: %v", err)
	}
	retryMW := middleware.Retry{
		MaxRetries:      maxRetries,
		InitialInterval: 5 * time.Millisecond,
		MaxInterval:     20 * time.Millisecond,
		Multiplier:      1.5,
		Logger:          testLogger,
		ShouldRetry: func(p middleware.RetryParams) bool {
			return commandoutbox.ShouldRetrySubscriberError(p.Err)
		},
	}

	chain := make([]message.HandlerMiddleware, 0, 3+len(extraInnerMW))
	chain = append(chain, poisonMW, retryMW.Middleware, middleware.Recoverer)
	chain = append(chain, extraInnerMW...)
	router.AddMiddleware(chain...)
	return router
}

func startRouter(t *testing.T, router *message.Router) context.CancelFunc {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- router.Run(ctx)
	}()
	select {
	case <-router.Running():
	case <-time.After(testWaitTimeout):
		cancel()
		t.Fatal("router failed to start")
	}
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil && !errors.Is(err, context.Canceled) {
				t.Errorf("router exited with error: %v", err)
			}
		case <-time.After(testShutdownTimeout):
			t.Errorf("router did not shut down within %s", testShutdownTimeout)
		}
	})
	return cancel
}

func attachForwarder(t *testing.T, router *message.Router, pub message.Publisher, table, offsetsTable, group string) {
	t.Helper()
	sub, err := commandoutbox.NewOutboxSubscriber(testPool, table, offsetsTable, group, testPollInterval, testLogger)
	if err != nil {
		t.Fatalf("NewOutboxSubscriber: %v", err)
	}
	if _, err = forwarder.NewForwarder(
		sub,
		pub,
		testLogger,
		forwarder.Config{
			ForwarderTopic: commandoutbox.OutboxTopic,
			HandlerName:    group,
			Router:         router,
		},
	); err != nil {
		t.Fatalf("NewForwarder: %v", err)
	}
}

func newConsumerDaemon(t *testing.T, handlers ...any) *consumer.Daemon {
	t.Helper()
	reg := consumer.NewRegistry()
	for _, h := range handlers {
		if err := reg.Add(h, consumer.WithStartFromBeginning()); err != nil {
			t.Fatalf("Registry.Add(%T): %v", h, err)
		}
	}
	d, err := consumer.New(
		testPool,
		testStore,
		reg,
		consumer.WithPollInterval(testPollInterval),
		consumer.WithDispatcherInterval(testPollInterval),
		consumer.WithRebalanceInterval(40*time.Millisecond),
		consumer.WithHeartbeatInterval(250*time.Millisecond),
		consumer.WithLeaderStrategy(consumer.LeaderStrategyAdvisory),
		consumer.WithInstancesTable("consumer_instances"),
		consumer.WithAssignmentsTable("consumer_assignments"),
		consumer.WithCheckpointsTable("consumer_checkpoints"),
	)
	if err != nil {
		t.Fatalf("consumer.New: %v", err)
	}
	return d
}

func startDaemon(t *testing.T, d *consumer.Daemon) context.CancelFunc {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- d.Start(ctx)
	}()
	waitCtx, waitCancel := context.WithTimeout(ctx, testWaitTimeout)
	defer waitCancel()
	if err := d.WaitReady(waitCtx); err != nil {
		cancel()
		t.Fatalf("daemon.WaitReady: %v", err)
	}
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil && !errors.Is(err, context.Canceled) {
				t.Errorf("daemon exited with error: %v", err)
			}
		case <-time.After(testShutdownTimeout):
			t.Errorf("daemon did not shut down within %s", testShutdownTimeout)
		}
	})
	return cancel
}

func appendTestEvent(t *testing.T, streamID, eventType string, payload []byte) store.PersistedEvent {
	t.Helper()
	ctx := context.Background()
	var persisted store.PersistedEvent
	err := pgx.BeginFunc(ctx, testPool, func(tx pgx.Tx) error {
		res, appErr := testStore.Append(ctx, tx, store.NoStream(), []store.Event{
			{
				StreamType:   "Order",
				StreamID:     streamID,
				EventID:      uuid.New(),
				EventType:    eventType,
				EventVersion: 1,
				Payload:      payload,
				Metadata:     []byte(`{}`),
				TraceID:      store.NullString{String: uuid.New().String(), Valid: true},
			},
		})
		if appErr != nil {
			return appErr
		}
		persisted = res.Events[0]
		return nil
	})
	if err != nil {
		t.Fatalf("appendTestEvent: %v", err)
	}
	return persisted
}

type cmdPayload struct {
	OrderID string `json:"order_id"`
	Label   string `json:"label"`
}

type cmdA struct{ OrderID string }
type cmdB struct{ OrderID string }
type placeOrderCmd struct{ OrderID string }
type sensitiveNoteCmd struct {
	PatientID string `json:"patient_id"`
	Note      string `json:"note"`
}

type funcTxReactor struct {
	name string
	fn   func(context.Context, pgx.Tx, store.PersistedEvent) error
}

func (r funcTxReactor) Name() string { return r.name }

//nolint:gocritic // hugeParam: matches consumer.TxReactor interface contract
func (r funcTxReactor) React(ctx context.Context, tx pgx.Tx, ev store.PersistedEvent) error {
	return r.fn(ctx, tx, ev)
}

func subscribePoison(t *testing.T, broker *gochannel.GoChannel) (getMsgs func() []*message.Message, stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	msgsCh, err := broker.Subscribe(ctx, commandoutbox.PoisonTopic)
	if err != nil {
		cancel()
		t.Fatalf("subscribe poison: %v", err)
	}
	var mu sync.Mutex
	var got []*message.Message
	done := make(chan struct{})
	go func() {
		defer close(done)
		for m := range msgsCh {
			cp := m.Copy()
			m.Ack()
			mu.Lock()
			got = append(got, cp)
			mu.Unlock()
		}
	}()
	cleanup := func() {
		cancel()
		<-done
	}
	t.Cleanup(cleanup)
	return func() []*message.Message {
		mu.Lock()
		defer mu.Unlock()
		out := make([]*message.Message, len(got))
		copy(out, got)
		return out
	}, cleanup
}

// #25 TxReactor -> cmd outbox: writes [CmdA, CmdB] atomically with checkpoint; forwarder delivers both to independent subscribers; command.Bus dispatches both.
func TestCase25_TxReactorCommandOutbox(t *testing.T) {
	resetDB(t)
	broker := newInMemBroker(t)
	router := newRouter(t, broker, 2)
	fwdRouter := newForwarderRouter(t)
	attachForwarder(t, fwdRouter, broker, commandoutbox.OutboxTable, commandoutbox.OutboxOffsetsTable, uniqueGroup("fwd25"))

	bus, err := command.NewBus()
	if err != nil {
		t.Fatalf("command.NewBus: %v", err)
	}
	var gotA, gotB atomic.Int32
	command.MustRegister(bus, command.Func[cmdA](func(_ context.Context, c cmdA) error {
		if c.OrderID == "ord-25" {
			gotA.Add(1)
		}
		return nil
	}))
	command.MustRegister(bus, command.Func[cmdB](func(_ context.Context, c cmdB) error {
		if c.OrderID == "ord-25" {
			gotB.Add(1)
		}
		return nil
	}))

	router.AddConsumerHandler("sub_cmd_a_25", topicCmdA, broker, func(msg *message.Message) error {
		var p cmdPayload
		if decErr := json.Unmarshal(msg.Payload, &p); decErr != nil {
			return failure.Permanent(decErr)
		}
		return bus.Dispatch(msg.Context(), cmdA{OrderID: p.OrderID})
	})
	router.AddConsumerHandler("sub_cmd_b_25", topicCmdB, broker, func(msg *message.Message) error {
		var p cmdPayload
		if decErr := json.Unmarshal(msg.Payload, &p); decErr != nil {
			return failure.Permanent(decErr)
		}
		return bus.Dispatch(msg.Context(), cmdB{OrderID: p.OrderID})
	})
	startRouter(t, router)
	startRouter(t, fwdRouter)

	reactor := funcTxReactor{
		name: "policy_25",
		fn: func(_ context.Context, tx pgx.Tx, ev store.PersistedEvent) error {
			pub, pubErr := commandoutbox.NewTxOutboxPublisher(tx, commandoutbox.OutboxTable, commandoutbox.OutboxTopic, testLogger)
			if pubErr != nil {
				return pubErr
			}
			for _, item := range []struct {
				topic string
				name  string
			}{
				{topicCmdA, "CmdA"},
				{topicCmdB, "CmdB"},
			} {
				payload, mErr := json.Marshal(cmdPayload{OrderID: ev.StreamID, Label: item.name})
				if mErr != nil {
					return mErr
				}
				env := messaging.Envelope{
					Kind:        messaging.KindCommand,
					Scope:       messaging.ScopeInternal,
					Type:        item.name,
					BC:          testBC,
					ContentType: messaging.ContentTypeJSON,
					EventID:     ev.EventID.String(),
					Encryption:  messaging.EncryptionNone,
				}
				if pErr := commandoutbox.PublishEnvelopeMessage(pub, item.topic, uuid.New().String(), env, payload); pErr != nil {
					return pErr
				}
			}
			return nil
		},
	}
	startDaemon(t, newConsumerDaemon(t, reactor))

	appendTestEvent(t, "ord-25", "OrderPlaced", []byte(`{}`))
	waitFor(t, "CmdA and CmdB dispatched", func() bool {
		return gotA.Load() == 1 && gotB.Load() == 1
	})

	var rows int
	if qErr := testPool.QueryRow(context.Background(), `SELECT COUNT(*) FROM outbox_messages`).Scan(&rows); qErr != nil {
		t.Fatalf("count outbox_messages: %v", qErr)
	}
	if rows != 2 {
		t.Fatalf("outbox_messages count = %d, want 2", rows)
	}
	var cpPos int64
	if qErr := testPool.QueryRow(context.Background(), `SELECT last_position FROM consumer_checkpoints WHERE handler_name = 'policy_25'`).Scan(&cpPos); qErr != nil {
		t.Fatalf("query checkpoint: %v", qErr)
	}
	if cpPos != 1 {
		t.Fatalf("checkpoint last_position = %d, want 1", cpPos)
	}
}

// #26 TxReactor rollback: writes CmdA, returns error -> zero rows in outbox_messages, checkpoint unchanged, zero phantom commands dispatched.
func TestCase26_TxReactorRollback(t *testing.T) {
	resetDB(t)
	broker := newInMemBroker(t)
	router := newRouter(t, broker, 1)
	fwdRouter := newForwarderRouter(t)
	attachForwarder(t, fwdRouter, broker, commandoutbox.OutboxTable, commandoutbox.OutboxOffsetsTable, uniqueGroup("fwd26"))

	var phantomCount atomic.Int32
	router.AddConsumerHandler("sub_cmd_a_26", topicCmdA, broker, func(_ *message.Message) error {
		phantomCount.Add(1)
		return nil
	})
	startRouter(t, router)
	startRouter(t, fwdRouter)

	var attempts atomic.Int32
	reactor := funcTxReactor{
		name: "policy_26",
		fn: func(_ context.Context, tx pgx.Tx, ev store.PersistedEvent) error {
			attempts.Add(1)
			pub, pubErr := commandoutbox.NewTxOutboxPublisher(tx, commandoutbox.OutboxTable, commandoutbox.OutboxTopic, testLogger)
			if pubErr != nil {
				return pubErr
			}
			env := messaging.Envelope{
				Kind:        messaging.KindCommand,
				Scope:       messaging.ScopeInternal,
				Type:        "CmdA",
				BC:          testBC,
				ContentType: messaging.ContentTypeJSON,
				EventID:     ev.EventID.String(),
				Encryption:  messaging.EncryptionNone,
			}
			if pErr := commandoutbox.PublishEnvelopeMessage(pub, topicCmdA, uuid.New().String(), env, []byte(`{"order_id":"ord-26"}`)); pErr != nil {
				return pErr
			}
			return errors.New("forced rollback after CmdA insert")
		},
	}

	reg := consumer.NewRegistry()
	if err := reg.Add(reactor, consumer.WithStartFromBeginning(), consumer.WithMaxRetries(1)); err != nil {
		t.Fatalf("Registry.Add: %v", err)
	}
	d, err := consumer.New(
		testPool,
		testStore,
		reg,
		consumer.WithPollInterval(testPollInterval),
		consumer.WithDispatcherInterval(testPollInterval),
		consumer.WithRebalanceInterval(40*time.Millisecond),
		consumer.WithLeaderStrategy(consumer.LeaderStrategyAdvisory),
		consumer.WithInstancesTable("consumer_instances"),
		consumer.WithAssignmentsTable("consumer_assignments"),
		consumer.WithCheckpointsTable("consumer_checkpoints"),
	)
	if err != nil {
		t.Fatalf("consumer.New: %v", err)
	}
	cancelDaemon := startDaemon(t, d)

	appendTestEvent(t, "ord-26", "OrderPlaced", []byte(`{}`))
	waitFor(t, "TxReactor attempted rollback", func() bool { return attempts.Load() >= 2 })
	cancelDaemon()

	var rows int
	if qErr := testPool.QueryRow(context.Background(), `SELECT COUNT(*) FROM outbox_messages`).Scan(&rows); qErr != nil {
		t.Fatalf("count outbox_messages: %v", qErr)
	}
	if rows != 0 {
		t.Fatalf("expected 0 outbox rows after rollback, got %d", rows)
	}
	var cpPos int64
	if qErr := testPool.QueryRow(context.Background(), `SELECT last_position FROM consumer_checkpoints WHERE handler_name = 'policy_26'`).Scan(&cpPos); qErr != nil {
		t.Fatalf("query checkpoint: %v", qErr)
	}
	if cpPos != 0 {
		t.Fatalf("expected unchanged checkpoint 0 after rollback, got %d", cpPos)
	}
	if phantomCount.Load() != 0 {
		t.Fatalf("expected 0 phantom commands dispatched, got %d", phantomCount.Load())
	}
}

// #27 Independent cmd failure: CmdA succeeds; CmdB fails transiently then succeeds (and subcase permanent rejection -> DLQ) without re-running CmdA or stalling cursor.
func TestCase27_IndependentCommandFailure(t *testing.T) {
	t.Run("transient retry succeeds without re-running CmdA", func(t *testing.T) {
		resetDB(t)
		broker := newInMemBroker(t)
		router := newRouter(t, broker, 3)
		fwdRouter := newForwarderRouter(t)
		attachForwarder(t, fwdRouter, broker, commandoutbox.OutboxTable, commandoutbox.OutboxOffsetsTable, uniqueGroup("fwd27a"))

		var countA, countB atomic.Int32
		router.AddConsumerHandler("sub_a_27t", topicCmdA, broker, func(_ *message.Message) error {
			countA.Add(1)
			return nil
		})
		router.AddConsumerHandler("sub_b_27t", topicCmdB, broker, func(_ *message.Message) error {
			if countB.Add(1) == 1 {
				return errors.New("transient downstream blip")
			}
			return nil
		})
		startRouter(t, router)
		startRouter(t, fwdRouter)

		reactor := funcTxReactor{
			name: "policy_27_transient",
			fn: func(_ context.Context, tx pgx.Tx, ev store.PersistedEvent) error {
				pub, pubErr := commandoutbox.NewTxOutboxPublisher(tx, commandoutbox.OutboxTable, commandoutbox.OutboxTopic, testLogger)
				if pubErr != nil {
					return pubErr
				}
				for _, tName := range []string{topicCmdA, topicCmdB} {
					env := messaging.Envelope{
						Kind:        messaging.KindCommand,
						Scope:       messaging.ScopeInternal,
						Type:        tName,
						BC:          testBC,
						ContentType: messaging.ContentTypeJSON,
						EventID:     ev.EventID.String(),
						Encryption:  messaging.EncryptionNone,
					}
					if err := commandoutbox.PublishEnvelopeMessage(pub, tName, uuid.New().String(), env, []byte(`{}`)); err != nil {
						return err
					}
				}
				return nil
			},
		}
		startDaemon(t, newConsumerDaemon(t, reactor))

		appendTestEvent(t, "ord-27-1", "OrderPlaced", []byte(`{}`))
		waitFor(t, "CmdA=1 and CmdB=2", func() bool {
			return countA.Load() == 1 && countB.Load() == 2
		})
		if countA.Load() != 1 {
			t.Fatalf("CmdA ran %d times, want 1", countA.Load())
		}
	})

	t.Run("permanent rejection DLQs CmdB without stalling upstream cursor", func(t *testing.T) {
		resetDB(t)
		broker := newInMemBroker(t)
		poisonMsgs, _ := subscribePoison(t, broker)
		router := newRouter(t, broker, 3)
		fwdRouter := newForwarderRouter(t)
		attachForwarder(t, fwdRouter, broker, commandoutbox.OutboxTable, commandoutbox.OutboxOffsetsTable, uniqueGroup("fwd27b"))

		var countA, countB atomic.Int32
		router.AddConsumerHandler("sub_a_27p", topicCmdA, broker, func(_ *message.Message) error {
			countA.Add(1)
			return nil
		})
		router.AddConsumerHandler("sub_b_27p", topicCmdB, broker, func(_ *message.Message) error {
			countB.Add(1)
			return command.Reject(errors.New("permanent business rule violation"))
		})
		startRouter(t, router)
		startRouter(t, fwdRouter)

		reactor := funcTxReactor{
			name: "policy_27_perm",
			fn: func(_ context.Context, tx pgx.Tx, ev store.PersistedEvent) error {
				pub, pubErr := commandoutbox.NewTxOutboxPublisher(tx, commandoutbox.OutboxTable, commandoutbox.OutboxTopic, testLogger)
				if pubErr != nil {
					return pubErr
				}
				for _, tName := range []string{topicCmdA, topicCmdB} {
					env := messaging.Envelope{
						Kind:        messaging.KindCommand,
						Scope:       messaging.ScopeInternal,
						Type:        tName,
						BC:          testBC,
						ContentType: messaging.ContentTypeJSON,
						EventID:     ev.EventID.String(),
						Encryption:  messaging.EncryptionNone,
					}
					if err := commandoutbox.PublishEnvelopeMessage(pub, tName, uuid.New().String(), env, []byte(`{}`)); err != nil {
						return err
					}
				}
				return nil
			},
		}
		startDaemon(t, newConsumerDaemon(t, reactor))

		appendTestEvent(t, "ord-27-2", "OrderPlaced", []byte(`{}`))
		appendTestEvent(t, "ord-27-3", "OrderPlaced", []byte(`{}`))

		waitFor(t, "both upstream events processed and CmdB DLQd", func() bool {
			return countA.Load() == 2 && len(poisonMsgs()) == 2
		})
		if countB.Load() != 2 {
			t.Fatalf("expected permanent rejection to bypass retries (2 attempts), got %d", countB.Load())
		}
		var cpPos int64
		if qErr := testPool.QueryRow(context.Background(), `SELECT last_position FROM consumer_checkpoints WHERE handler_name = 'policy_27_perm'`).Scan(&cpPos); qErr != nil {
			t.Fatalf("query checkpoint: %v", qErr)
		}
		if cpPos != 2 {
			t.Fatalf("upstream cursor stalled at %d, want 2", cpPos)
		}
	})
}

// #28 Intra-BC event outbox: State-Based write commits aggregate row + intra-BC event atomically; subscriber updates projection; kind=event, scope=internal preserved.
func TestCase28_IntraBCEventOutbox(t *testing.T) {
	resetDB(t)
	broker := newInMemBroker(t)
	router := newRouter(t, broker, 1)
	fwdRouter := newForwarderRouter(t)
	attachForwarder(t, fwdRouter, broker, commandoutbox.OutboxTable, commandoutbox.OutboxOffsetsTable, uniqueGroup("fwd28"))

	var gotKind, gotScope string
	var mu sync.Mutex
	router.AddConsumerHandler("proj_order_28", topicInternalEvent, broker, func(msg *message.Message) error {
		env, err := messaging.ParseFromMap(msg.Metadata)
		if err != nil {
			return failure.Permanent(err)
		}
		mu.Lock()
		gotKind = string(env.Kind)
		gotScope = string(env.Scope)
		mu.Unlock()
		var p struct {
			OrderID string `json:"order_id"`
			Status  string `json:"status"`
		}
		if err = json.Unmarshal(msg.Payload, &p); err != nil {
			return failure.Permanent(err)
		}
		_, err = testPool.Exec(msg.Context(), `
			INSERT INTO orders_projection (order_id, status) VALUES ($1, $2)
			ON CONFLICT (order_id) DO UPDATE SET status = EXCLUDED.status
		`, p.OrderID, p.Status)
		return err
	})
	startRouter(t, router)
	startRouter(t, fwdRouter)

	// Use QueryExecModeExec pool to verify []byte -> text JSON adapter end-to-end!
	err := pgx.BeginFunc(context.Background(), testExecPool, func(tx pgx.Tx) error {
		if _, exErr := tx.Exec(context.Background(), `INSERT INTO orders_state (order_id, status) VALUES ('ord-28', 'confirmed')`); exErr != nil {
			return exErr
		}
		pub, pubErr := commandoutbox.NewTxOutboxPublisher(tx, commandoutbox.OutboxTable, commandoutbox.OutboxTopic, testLogger)
		if pubErr != nil {
			return pubErr
		}
		env := messaging.Envelope{
			Kind:        messaging.KindEvent,
			Scope:       messaging.ScopeInternal,
			Type:        "OrderUpdated",
			BC:          testBC,
			ContentType: messaging.ContentTypeJSON,
			EventID:     uuid.New().String(),
			Encryption:  messaging.EncryptionNone,
		}
		return commandoutbox.PublishEnvelopeMessage(pub, topicInternalEvent, uuid.New().String(), env, []byte(`{"order_id":"ord-28","status":"confirmed"}`))
	})
	if err != nil {
		t.Fatalf("atomic state+outbox tx (QueryExecModeExec): %v", err)
	}

	waitFor(t, "projection updated", func() bool {
		var st string
		qErr := testPool.QueryRow(context.Background(), `SELECT status FROM orders_projection WHERE order_id = 'ord-28'`).Scan(&st)
		return qErr == nil && st == "confirmed"
	})

	mu.Lock()
	defer mu.Unlock()
	if gotKind != "event" || gotScope != "internal" {
		t.Fatalf("headers = (kind=%q, scope=%q), want (event, internal)", gotKind, gotScope)
	}
}

// #29 Cross-BC contract outbox: publishes event + contract; forwarder preserves UUID and all eventsalsa_* headers across topic change.
func TestCase29_CrossBCContractOutbox(t *testing.T) {
	resetDB(t)
	broker := newInMemBroker(t)
	router := newRouter(t, broker, 1)
	fwdRouter := newForwarderRouter(t)
	attachForwarder(t, fwdRouter, broker, commandoutbox.OutboxTable, commandoutbox.OutboxOffsetsTable, uniqueGroup("fwd29"))

	wantUUID := uuid.New().String()
	wantEnv := messaging.Envelope{
		Kind:        messaging.KindEvent,
		Scope:       messaging.ScopeContract,
		Type:        "OrderPlacedV1",
		BC:          testBC,
		ContentType: messaging.ContentTypeJSON,
		TraceID:     "trace-29",
		CausationID: "cmd-29",
		EventID:     "evt-29",
		Encryption:  messaging.EncryptionNone,
	}

	var gotUUID string
	var gotEnv messaging.Envelope
	var gotDone atomic.Bool
	router.AddConsumerHandler("sub_contract_29", topicContractEvent, broker, func(msg *message.Message) error {
		env, err := messaging.ParseFromMap(msg.Metadata)
		if err != nil {
			return err
		}
		gotUUID = msg.UUID
		gotEnv = env
		gotDone.Store(true)
		return nil
	})
	startRouter(t, router)
	startRouter(t, fwdRouter)

	err := pgx.BeginFunc(context.Background(), testExecPool, func(tx pgx.Tx) error {
		pub, pubErr := commandoutbox.NewTxOutboxPublisher(tx, commandoutbox.OutboxTable, commandoutbox.OutboxTopic, testLogger)
		if pubErr != nil {
			return pubErr
		}
		return commandoutbox.PublishEnvelopeMessage(pub, topicContractEvent, wantUUID, wantEnv, []byte(`{"order_id":"ord-29"}`))
	})
	if err != nil {
		t.Fatalf("publish contract: %v", err)
	}

	waitFor(t, "contract delivered", gotDone.Load)
	if gotUUID != wantUUID {
		t.Fatalf("UUID changed across forwarder: got %q, want %q", gotUUID, wantUUID)
	}
	if gotEnv != wantEnv {
		t.Fatalf("envelope headers changed across forwarder:\ngot:  %+v\nwant: %+v", gotEnv, wantEnv)
	}
}

// #30 Multi-replica forwarder: 3 concurrent forwarder.NewForwarder instances sharing one consumer group -> FOR UPDATE offset lock prevents duplicates; every row published exactly once in order.
func TestCase30_MultiReplicaForwarder(t *testing.T) {
	resetDB(t)
	broker := newInMemBroker(t)
	sharedGroup := uniqueGroup("fwd30_shared")

	// Pre-seed zero offset row (matching recommended migration) before concurrent replicas start.
	if _, err := testPool.Exec(
		context.Background(),
		`INSERT INTO outbox_offsets (consumer_group, offset_acked, last_processed_transaction_id) VALUES ($1, 0, '0') ON CONFLICT DO NOTHING`,
		sharedGroup,
	); err != nil {
		t.Fatalf("seed zero offset: %v", err)
	}

	const destTopic = "orders.multi_replica"
	var mu sync.Mutex
	var published []string
	var received []string

	// Record Publish calls synchronously at the forwarder boundary: gochannel
	// delivers via a fresh goroutine per Publish when
	// BlockPublishUntilSubscriberAck is false, which can reorder delivery
	// even though FOR UPDATE serializes forwarder publishes strictly in order.
	recPub := &recordingPublisher{
		inner: broker,
		onPublish: func(topic string, msgs ...*message.Message) {
			if topic != destTopic {
				return
			}
			mu.Lock()
			for _, m := range msgs {
				published = append(published, m.UUID)
			}
			mu.Unlock()
		},
	}

	subRouter := newRouter(t, broker, 1)
	subRouter.AddConsumerHandler("sub_30", destTopic, broker, func(msg *message.Message) error {
		mu.Lock()
		received = append(received, msg.UUID)
		mu.Unlock()
		return nil
	})
	startRouter(t, subRouter)

	for i := range 3 {
		r := newForwarderRouter(t)
		sub, err := commandoutbox.NewOutboxSubscriber(testPool, commandoutbox.OutboxTable, commandoutbox.OutboxOffsetsTable, sharedGroup, 10*time.Millisecond, testLogger)
		if err != nil {
			t.Fatalf("replica %d subscriber: %v", i, err)
		}
		if _, err = forwarder.NewForwarder(
			sub,
			recPub,
			testLogger,
			forwarder.Config{
				ForwarderTopic: commandoutbox.OutboxTopic,
				HandlerName:    fmt.Sprintf("%s_replica_%d", sharedGroup, i),
				Router:         r,
			},
		); err != nil {
			t.Fatalf("replica %d forwarder: %v", i, err)
		}
		startRouter(t, r)
	}

	const total = 15
	want := make([]string, 0, total)
	for i := range total {
		id := fmt.Sprintf("00000000-0000-4000-8000-%012d", i+1)
		want = append(want, id)
		err := pgx.BeginFunc(context.Background(), testExecPool, func(tx pgx.Tx) error {
			pub, pubErr := commandoutbox.NewTxOutboxPublisher(tx, commandoutbox.OutboxTable, commandoutbox.OutboxTopic, testLogger)
			if pubErr != nil {
				return pubErr
			}
			env := messaging.Envelope{
				Kind:        messaging.KindEvent,
				Scope:       messaging.ScopeInternal,
				Type:        "SeqEvent",
				BC:          testBC,
				ContentType: messaging.ContentTypeJSON,
				Encryption:  messaging.EncryptionNone,
			}
			return commandoutbox.PublishEnvelopeMessage(pub, destTopic, id, env, []byte(fmt.Sprintf(`{"seq":%d}`, i)))
		})
		if err != nil {
			t.Fatalf("publish seq %d: %v", i, err)
		}
	}

	waitFor(t, "all 15 messages forwarded once", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(received) >= total
	})
	// Brief quiet window to catch any late duplicate from sibling replicas.
	time.Sleep(150 * time.Millisecond)

	mu.Lock()
	defer mu.Unlock()
	if len(published) != total {
		t.Fatalf("published %d messages, want exactly %d (duplicates detected: %v)", len(published), total, published)
	}
	for i := range total {
		if published[i] != want[i] {
			t.Fatalf("forwarder publish order mismatch at index %d: got %q, want %q", i, published[i], want[i])
		}
	}
	if len(received) != total {
		t.Fatalf("received %d messages, want exactly %d (duplicates detected: %v)", len(received), total, received)
	}
}

type recordingPublisher struct {
	inner     message.Publisher
	onPublish func(topic string, msgs ...*message.Message)
}

func (p *recordingPublisher) Publish(topic string, msgs ...*message.Message) error {
	p.onPublish(topic, msgs...)
	return p.inner.Publish(topic, msgs...)
}

func (p *recordingPublisher) Close() error {
	return nil
}

func dropPartitionedTables(t *testing.T) {
	t.Helper()
	if _, err := testPool.Exec(context.Background(), `DROP TABLE IF EXISTS outbox_messages_partitioned CASCADE; DROP TABLE IF EXISTS outbox_offsets_partitioned CASCADE;`); err != nil {
		t.Fatalf("drop partitioned tables: %v", err)
	}
}

// #31 Daily partition + retention (PRIMARY KEY ("transaction_id", "offset", "created_at")).
func TestCase31_DailyPartitionAndRetention(t *testing.T) {
	ctx := context.Background()
	dropPartitionedTables(t)
	t.Cleanup(func() { dropPartitionedTables(t) })

	oldDay := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	today := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	if err := commandoutbox.EnsurePartitionedOutboxSchema(ctx, testPool, []time.Time{oldDay, today}); err != nil {
		t.Fatalf("EnsurePartitionedOutboxSchema: %v", err)
	}

	if _, err := testPool.Exec(ctx, `
		INSERT INTO outbox_messages_partitioned (uuid, created_at, payload, metadata, transaction_id)
		VALUES
			($1, $2, $3, $4, pg_current_xact_id()),
			($5, $6, $7, $8, pg_current_xact_id())
	`,
		uuid.New().String(), oldDay, []byte("old-payload"), `{}`,
		uuid.New().String(), today, []byte("active-payload"), `{}`,
	); err != nil {
		t.Fatalf("insert partitioned rows: %v", err)
	}

	// Advance consumer group past both rows.
	group := uniqueGroup("fwd31")
	var maxXID string
	var maxOffset int64
	if err := testPool.QueryRow(ctx, `
		SELECT transaction_id::text, "offset"
		FROM outbox_messages_partitioned
		ORDER BY transaction_id DESC, "offset" DESC
		LIMIT 1
	`).Scan(&maxXID, &maxOffset); err != nil {
		t.Fatalf("query max cursor: %v", err)
	}
	if _, err := testPool.Exec(ctx, `
		INSERT INTO outbox_offsets_partitioned (consumer_group, offset_acked, last_processed_transaction_id)
		VALUES ($1, $2, $3::xid8)
	`, group, maxOffset, maxXID); err != nil {
		t.Fatalf("seed advanced offset: %v", err)
	}

	cutoff := time.Date(2026, 11, 21, 0, 0, 0, 0, time.UTC)
	dropped, err := commandoutbox.DropExpiredPartitions(ctx, testPool, commandoutbox.PartitionedOutboxTable, commandoutbox.PartitionedOffsetsTable, cutoff)
	if err != nil {
		t.Fatalf("DropExpiredPartitions: %v", err)
	}
	if len(dropped) != 1 || dropped[0] != "outbox_messages_partitioned_2026_11_01" {
		t.Fatalf("dropped = %v, want [outbox_messages_partitioned_2026_11_01]", dropped)
	}

	var remaining int
	if err = testPool.QueryRow(ctx, `SELECT COUNT(*) FROM outbox_messages_partitioned`).Scan(&remaining); err != nil {
		t.Fatalf("count active partition rows: %v", err)
	}
	if remaining != 1 {
		t.Fatalf("remaining rows = %d, want 1 (active partition unaffected)", remaining)
	}
}

// #32 Partition safety guard: refuses to drop expired partition while a consumer group offset lags inside it.
func TestCase32_PartitionSafetyGuard(t *testing.T) {
	ctx := context.Background()
	dropPartitionedTables(t)
	t.Cleanup(func() { dropPartitionedTables(t) })

	oldDay := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	if err := commandoutbox.EnsurePartitionedOutboxSchema(ctx, testPool, []time.Time{oldDay}); err != nil {
		t.Fatalf("EnsurePartitionedOutboxSchema: %v", err)
	}
	if _, err := testPool.Exec(ctx, `
		INSERT INTO outbox_messages_partitioned (uuid, created_at, payload, metadata, transaction_id)
		VALUES ($1, $2, $3, $4, pg_current_xact_id())
	`, uuid.New().String(), oldDay, []byte("unread-old"), `{}`); err != nil {
		t.Fatalf("insert old row: %v", err)
	}

	// Lagging consumer group stuck at zero offset.
	if _, err := testPool.Exec(ctx, `
		INSERT INTO outbox_offsets_partitioned (consumer_group, offset_acked, last_processed_transaction_id)
		VALUES ($1, 0, '0')
	`, uniqueGroup("lagging32")); err != nil {
		t.Fatalf("insert lagging offset: %v", err)
	}

	cutoff := time.Date(2026, 11, 21, 0, 0, 0, 0, time.UTC)
	dropped, err := commandoutbox.DropExpiredPartitions(ctx, testPool, commandoutbox.PartitionedOutboxTable, commandoutbox.PartitionedOffsetsTable, cutoff)
	if !errors.Is(err, commandoutbox.ErrPartitionHasLaggingConsumer) {
		t.Fatalf("expected ErrPartitionHasLaggingConsumer, got dropped=%v err=%v", dropped, err)
	}

	var stillThere int
	if err = testPool.QueryRow(ctx, `SELECT COUNT(*) FROM outbox_messages_partitioned`).Scan(&stillThere); err != nil {
		t.Fatalf("verify row intact: %v", err)
	}
	if stillThere != 1 {
		t.Fatalf("partition was dropped despite lagging consumer! rows=%d", stillThere)
	}
}

// #33 entity DEK happy path: ciphertext on disk (no plaintext leak) -> forward -> decrypt with BuildAAD -> dispatch plaintext.
func TestCase33_EntityDEKHappyPath(t *testing.T) {
	resetDB(t)
	broker := newInMemBroker(t)
	decryptMW := commandoutbox.NewDecryptMiddleware(testEnv, testKeyStore, testPool)
	router := newRouter(t, broker, 2)
	fwdRouter := newForwarderRouter(t)
	attachForwarder(t, fwdRouter, broker, commandoutbox.OutboxTable, commandoutbox.OutboxOffsetsTable, uniqueGroup("fwd33"))

	bus, err := command.NewBus()
	if err != nil {
		t.Fatalf("NewBus: %v", err)
	}
	var gotNote string
	var gotDone atomic.Bool
	command.MustRegister(bus, command.Func[sensitiveNoteCmd](func(_ context.Context, c sensitiveNoteCmd) error {
		gotNote = c.Note
		gotDone.Store(true)
		return nil
	}))
	router.AddConsumerHandler("sub_enc_33", topicSensitiveCmd, broker, func(msg *message.Message) error {
		var c sensitiveNoteCmd
		if unErr := json.Unmarshal(msg.Payload, &c); unErr != nil {
			return failure.Permanent(unErr)
		}
		return bus.Dispatch(msg.Context(), c)
	}).AddMiddleware(decryptMW)
	startRouter(t, router)
	startRouter(t, fwdRouter)

	secret := "SUPER-SECRET-PATIENT-DIAGNOSIS-33"
	msgUUID := uuid.New().String()
	plaintext, err := json.Marshal(sensitiveNoteCmd{PatientID: "pat-33", Note: secret})
	if err != nil {
		t.Fatalf("marshal plaintext: %v", err)
	}

	err = pgx.BeginFunc(context.Background(), testExecPool, func(tx pgx.Tx) error {
		ct, encHdr, encErr := commandoutbox.EncryptPayload(
			context.Background(), testEnv, testKeyStore, tx,
			"patient", "pat-33", msgUUID, "StorePatientNote", testBC, plaintext,
		)
		if encErr != nil {
			return encErr
		}
		pub, pubErr := commandoutbox.NewTxOutboxPublisher(tx, commandoutbox.OutboxTable, commandoutbox.OutboxTopic, testLogger)
		if pubErr != nil {
			return pubErr
		}
		env := messaging.Envelope{
			Kind:        messaging.KindCommand,
			Scope:       messaging.ScopeInternal,
			Type:        "StorePatientNote",
			BC:          testBC,
			ContentType: messaging.ContentTypeJSON,
			Encryption:  messaging.EncryptionEntity,
			Enc:         encHdr,
		}
		return commandoutbox.PublishEnvelopeMessage(pub, topicSensitiveCmd, msgUUID, env, ct)
	})
	if err != nil {
		t.Fatalf("publish encrypted command: %v", err)
	}

	// Verify outbox_messages.payload stores ciphertext (no plaintext substring on disk!).
	var rawPayload []byte
	if err = testPool.QueryRow(context.Background(), `SELECT payload FROM outbox_messages ORDER BY "offset" DESC LIMIT 1`).Scan(&rawPayload); err != nil {
		t.Fatalf("inspect outbox payload: %v", err)
	}
	if bytes.Contains(rawPayload, []byte(secret)) {
		t.Fatalf("plaintext secret leaked in outbox_messages.payload!")
	}
	var envRow struct {
		UUID    string `json:"uuid"`
		Payload []byte `json:"payload"`
	}
	if err = json.Unmarshal(rawPayload, &envRow); err != nil {
		t.Fatalf("unmarshal forwarder envelope: %v", err)
	}
	if envRow.UUID != msgUUID {
		t.Fatalf("inner envelope uuid = %q, want %q", envRow.UUID, msgUUID)
	}
	if bytes.Contains(envRow.Payload, []byte(secret)) {
		t.Fatalf("plaintext secret leaked inside forwarder inner payload!")
	}

	waitFor(t, "encrypted command decrypted and dispatched", gotDone.Load)
	if gotNote != secret {
		t.Fatalf("dispatched note = %q, want %q", gotNote, secret)
	}
}

// #34 entity DEK shredded before delivery: DestroyKeys -> ErrKeyDestroyed tombstone acks & skips cleanly (zero retry storm, zero DLQ, zero command dispatched).
func TestCase34_EntityDEKShreddedBeforeDelivery(t *testing.T) {
	resetDB(t)
	broker := newInMemBroker(t)
	poisonMsgs, _ := subscribePoison(t, broker)

	var skipped atomic.Int32
	var dispatched atomic.Int32
	decryptMW := commandoutbox.NewDecryptMiddleware(
		testEnv, testKeyStore, testPool,
		commandoutbox.OnDestroyedSkipped(func(_ *message.Message) {
			skipped.Add(1)
		}),
	)
	router := newRouter(t, broker, 3)
	fwdRouter := newForwarderRouter(t)
	attachForwarder(t, fwdRouter, broker, commandoutbox.OutboxTable, commandoutbox.OutboxOffsetsTable, uniqueGroup("fwd34"))

	router.AddConsumerHandler("sub_enc_34", topicSensitiveCmd, broker, func(_ *message.Message) error {
		dispatched.Add(1)
		return nil
	}).AddMiddleware(decryptMW)

	// Enqueue encrypted command BEFORE starting forwarder so we can shred its DEK prior to delivery.
	msgUUID := uuid.New().String()
	plaintext, err := json.Marshal(sensitiveNoteCmd{PatientID: "pat-34", Note: "ERASURE-ME"})
	if err != nil {
		t.Fatalf("marshal plaintext: %v", err)
	}
	err = pgx.BeginFunc(context.Background(), testExecPool, func(tx pgx.Tx) error {
		ct, encHdr, encErr := commandoutbox.EncryptPayload(
			context.Background(), testEnv, testKeyStore, tx,
			"patient", "pat-34", msgUUID, "StorePatientNote", testBC, plaintext,
		)
		if encErr != nil {
			return encErr
		}
		pub, pubErr := commandoutbox.NewTxOutboxPublisher(tx, commandoutbox.OutboxTable, commandoutbox.OutboxTopic, testLogger)
		if pubErr != nil {
			return pubErr
		}
		env := messaging.Envelope{
			Kind:        messaging.KindCommand,
			Scope:       messaging.ScopeInternal,
			Type:        "StorePatientNote",
			BC:          testBC,
			ContentType: messaging.ContentTypeJSON,
			Encryption:  messaging.EncryptionEntity,
			Enc:         encHdr,
		}
		return commandoutbox.PublishEnvelopeMessage(pub, topicSensitiveCmd, msgUUID, env, ct)
	})
	if err != nil {
		t.Fatalf("publish encrypted command: %v", err)
	}

	// Crypto-shred entity key before delivery.
	if err = testKeyStore.DestroyKeys(context.Background(), testPool, "patient", "pat-34"); err != nil {
		t.Fatalf("DestroyKeys: %v", err)
	}

	startRouter(t, router)
	startRouter(t, fwdRouter)
	waitFor(t, "shredded message acked & skipped", func() bool { return skipped.Load() == 1 })
	time.Sleep(100 * time.Millisecond)

	if dispatched.Load() != 0 {
		t.Fatalf("shredded message must never dispatch, got %d", dispatched.Load())
	}
	if len(poisonMsgs()) != 0 {
		t.Fatalf("shredded message must not enter poison queue, got %d", len(poisonMsgs()))
	}
	if skipped.Load() != 1 {
		t.Fatalf("expected exactly 1 clean skip (zero retry storm), got %d", skipped.Load())
	}
}

// #35 bucket DEK happy + expire: outbox_day YYYY-MM-DD deliver & decrypt; DestroyKeys renders expired DLQ copy permanently unreadable.
func TestCase35_BucketDEKHappyAndExpire(t *testing.T) {
	resetDB(t)
	broker := newInMemBroker(t)
	poisonMsgs, _ := subscribePoison(t, broker)

	decryptMW := commandoutbox.NewDecryptMiddleware(testEnv, testKeyStore, testPool)
	router := newRouter(t, broker, 1)
	fwdRouter := newForwarderRouter(t)
	attachForwarder(t, fwdRouter, broker, commandoutbox.OutboxTable, commandoutbox.OutboxOffsetsTable, uniqueGroup("fwd35"))

	var gotOK atomic.Int32
	router.AddConsumerHandler("sub_bucket_35", topicSensitiveCmd, broker, func(msg *message.Message) error {
		if bytes.Contains(msg.Payload, []byte("poison-this")) {
			return command.Reject(errors.New("dlq copy test"))
		}
		if bytes.Contains(msg.Payload, []byte("happy-bucket")) {
			gotOK.Add(1)
		}
		return nil
	}).AddMiddleware(decryptMW)
	startRouter(t, router)
	startRouter(t, fwdRouter)

	bucketID := "2026-12-22"
	for _, body := range []string{"happy-bucket", "poison-this"} {
		msgUUID := uuid.New().String()
		plaintext := []byte(fmt.Sprintf(`{"note":%q}`, body))
		err := pgx.BeginFunc(context.Background(), testExecPool, func(tx pgx.Tx) error {
			ct, encHdr, encErr := commandoutbox.EncryptPayload(
				context.Background(), testEnv, testKeyStore, tx,
				"outbox_day", bucketID, msgUUID, "StorePatientNote", testBC, plaintext,
			)
			if encErr != nil {
				return encErr
			}
			pub, pubErr := commandoutbox.NewTxOutboxPublisher(tx, commandoutbox.OutboxTable, commandoutbox.OutboxTopic, testLogger)
			if pubErr != nil {
				return pubErr
			}
			env := messaging.Envelope{
				Kind:        messaging.KindCommand,
				Scope:       messaging.ScopeInternal,
				Type:        "StorePatientNote",
				BC:          testBC,
				ContentType: messaging.ContentTypeJSON,
				Encryption:  messaging.EncryptionBucket,
				Enc:         encHdr,
			}
			return commandoutbox.PublishEnvelopeMessage(pub, topicSensitiveCmd, msgUUID, env, ct)
		})
		if err != nil {
			t.Fatalf("publish bucket msg %s: %v", body, err)
		}
	}

	waitFor(t, "happy bucket delivered and poisoned copy stored", func() bool {
		return gotOK.Load() == 1 && len(poisonMsgs()) == 1
	})

	dlqMsg := poisonMsgs()[0]
	if bytes.Contains(dlqMsg.Payload, []byte("poison-this")) {
		t.Fatal("DLQ leaked plaintext bucket payload!")
	}
	dlqEnv, err := messaging.ParseFromMap(dlqMsg.Metadata)
	if err != nil {
		t.Fatalf("parse DLQ envelope: %v", err)
	}
	if dlqEnv.Encryption != messaging.EncryptionBucket || dlqEnv.Enc.Scope != "outbox_day" || dlqEnv.Enc.ScopeID != bucketID {
		t.Fatalf("unexpected DLQ encryption envelope: %+v", dlqEnv)
	}

	// Expire the bucket key; DLQ copy becomes permanently unreadable!
	if err = testKeyStore.DestroyKeys(context.Background(), testPool, "outbox_day", bucketID); err != nil {
		t.Fatalf("DestroyKeys(outbox_day): %v", err)
	}
	if _, err = testKeyStore.GetKey(context.Background(), testPool, "outbox_day", bucketID, dlqEnv.Enc.KeyVersion); !errors.Is(err, encryption.ErrKeyNotFound) {
		t.Fatalf("expected ErrKeyNotFound after bucket expiry, got %v", err)
	}
	destroyed, err := testKeyStore.IsDestroyed(context.Background(), testPool, "outbox_day", bucketID)
	if err != nil || !destroyed {
		t.Fatalf("expected bucket tombstone destroyed=true, got destroyed=%v err=%v", destroyed, err)
	}
}

// #36 AAD survives forwarder: encrypt against BuildAAD(msg.UUID, type, bc), publish to outbox_messages, forward to commands.place_order -> decrypt succeeds despite topic change.
func TestCase36_AADSurvivesForwarder(t *testing.T) {
	resetDB(t)
	broker := newInMemBroker(t)
	decryptMW := commandoutbox.NewDecryptMiddleware(testEnv, testKeyStore, testPool)
	router := newRouter(t, broker, 1)
	fwdRouter := newForwarderRouter(t)
	attachForwarder(t, fwdRouter, broker, commandoutbox.OutboxTable, commandoutbox.OutboxOffsetsTable, uniqueGroup("fwd36"))

	var gotTopic string
	var gotPayload string
	var done atomic.Bool
	router.AddConsumerHandler("sub_36", topicPlaceOrder, broker, func(msg *message.Message) error {
		gotTopic = message.SubscribeTopicFromCtx(msg.Context())
		gotPayload = string(msg.Payload)
		done.Store(true)
		return nil
	}).AddMiddleware(decryptMW)
	startRouter(t, router)
	startRouter(t, fwdRouter)

	msgUUID := uuid.New().String()
	want := `{"order_id":"ord-36"}`
	err := pgx.BeginFunc(context.Background(), testExecPool, func(tx pgx.Tx) error {
		ct, encHdr, encErr := commandoutbox.EncryptPayload(
			context.Background(), testEnv, testKeyStore, tx,
			"order", "ord-36", msgUUID, "PlaceOrder", testBC, []byte(want),
		)
		if encErr != nil {
			return encErr
		}
		pub, pubErr := commandoutbox.NewTxOutboxPublisher(tx, commandoutbox.OutboxTable, commandoutbox.OutboxTopic, testLogger)
		if pubErr != nil {
			return pubErr
		}
		env := messaging.Envelope{
			Kind:        messaging.KindCommand,
			Scope:       messaging.ScopeInternal,
			Type:        "PlaceOrder",
			BC:          testBC,
			ContentType: messaging.ContentTypeJSON,
			Encryption:  messaging.EncryptionEntity,
			Enc:         encHdr,
		}
		return commandoutbox.PublishEnvelopeMessage(pub, topicPlaceOrder, msgUUID, env, ct)
	})
	if err != nil {
		t.Fatalf("publish: %v", err)
	}

	waitFor(t, "forwarded and decrypted on destination topic", done.Load)
	if gotTopic != topicPlaceOrder {
		t.Fatalf("destination topic = %q, want %q", gotTopic, topicPlaceOrder)
	}
	if gotPayload != want {
		t.Fatalf("decrypted payload = %q, want %q", gotPayload, want)
	}
}

// #37 AAD tamper / replay: mutate msg.UUID, eventsalsa_type, or eventsalsa_bc -> decrypt fails auth (permanent error -> DLQ, never dispatched).
func TestCase37_AADTamperReplay(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(uuid string, env *messaging.Envelope) string
	}{
		{
			name: "tampered uuid",
			mutate: func(_ string, _ *messaging.Envelope) string {
				return uuid.New().String()
			},
		},
		{
			name: "tampered eventsalsa_type",
			mutate: func(id string, env *messaging.Envelope) string {
				env.Type = "DifferentCommand"
				return id
			},
		},
		{
			name: "tampered eventsalsa_bc",
			mutate: func(id string, env *messaging.Envelope) string {
				env.BC = "other_bc"
				return id
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resetDB(t)
			broker := newInMemBroker(t)
			poisonMsgs, _ := subscribePoison(t, broker)

			decryptMW := commandoutbox.NewDecryptMiddleware(testEnv, testKeyStore, testPool)
			router := newRouter(t, broker, 3)
			fwdRouter := newForwarderRouter(t)
			attachForwarder(t, fwdRouter, broker, commandoutbox.OutboxTable, commandoutbox.OutboxOffsetsTable, uniqueGroup("fwd37"))

			var dispatched atomic.Int32
			router.AddConsumerHandler("sub_37", topicPlaceOrder, broker, func(_ *message.Message) error {
				dispatched.Add(1)
				return nil
			}).AddMiddleware(decryptMW)
			startRouter(t, router)
			startRouter(t, fwdRouter)

			origUUID := uuid.New().String()
			err := pgx.BeginFunc(context.Background(), testExecPool, func(tx pgx.Tx) error {
				ct, encHdr, encErr := commandoutbox.EncryptPayload(
					context.Background(), testEnv, testKeyStore, tx,
					"order", "ord-37", origUUID, "PlaceOrder", testBC, []byte(`{"order_id":"ord-37"}`),
				)
				if encErr != nil {
					return encErr
				}
				env := messaging.Envelope{
					Kind:        messaging.KindCommand,
					Scope:       messaging.ScopeInternal,
					Type:        "PlaceOrder",
					BC:          testBC,
					ContentType: messaging.ContentTypeJSON,
					Encryption:  messaging.EncryptionEntity,
					Enc:         encHdr,
				}
				tamperedUUID := tc.mutate(origUUID, &env)
				pub, pubErr := commandoutbox.NewTxOutboxPublisher(tx, commandoutbox.OutboxTable, commandoutbox.OutboxTopic, testLogger)
				if pubErr != nil {
					return pubErr
				}
				return commandoutbox.PublishEnvelopeMessage(pub, topicPlaceOrder, tamperedUUID, env, ct)
			})
			if err != nil {
				t.Fatalf("publish tampered: %v", err)
			}

			waitFor(t, "tampered message routed to DLQ", func() bool { return len(poisonMsgs()) == 1 })
			if dispatched.Load() != 0 {
				t.Fatalf("tampered message must never dispatch, got %d", dispatched.Load())
			}
			reason := poisonMsgs()[0].Metadata.Get(middleware.ReasonForPoisonedKey)
			if !bytes.Contains([]byte(reason), []byte("decrypt payload")) {
				t.Fatalf("expected AAD decrypt failure reason in DLQ, got %q", reason)
			}
		})
	}
}

// #38 DLQ ciphertext invariant: encrypted command exhausts retries -> stored in eventsalsa.poison with eventsalsa_encryption != "none" and ciphertext payload (zero plaintext leak!).
func TestCase38_DLQCiphertextInvariant(t *testing.T) {
	resetDB(t)
	broker := newInMemBroker(t)
	poisonMsgs, _ := subscribePoison(t, broker)

	decryptMW := commandoutbox.NewDecryptMiddleware(testEnv, testKeyStore, testPool)
	router := newRouter(t, broker, 2)
	fwdRouter := newForwarderRouter(t)
	attachForwarder(t, fwdRouter, broker, commandoutbox.OutboxTable, commandoutbox.OutboxOffsetsTable, uniqueGroup("fwd38"))

	var attempts atomic.Int32
	secret := "TOP-SECRET-DLQ-CHECK-38"
	router.AddConsumerHandler("sub_38", topicSensitiveCmd, broker, func(msg *message.Message) error {
		attempts.Add(1)
		// Prove handler actually received decrypted plaintext before failing transiently!
		if !bytes.Contains(msg.Payload, []byte(secret)) {
			return failure.Permanent(errors.New("expected decrypted plaintext inside handler"))
		}
		return errors.New("transient failure exhausting retries")
	}).AddMiddleware(decryptMW)
	startRouter(t, router)
	startRouter(t, fwdRouter)

	msgUUID := uuid.New().String()
	plaintext, err := json.Marshal(sensitiveNoteCmd{PatientID: "pat-38", Note: secret})
	if err != nil {
		t.Fatalf("marshal plaintext: %v", err)
	}
	err = pgx.BeginFunc(context.Background(), testExecPool, func(tx pgx.Tx) error {
		ct, encHdr, encErr := commandoutbox.EncryptPayload(
			context.Background(), testEnv, testKeyStore, tx,
			"patient", "pat-38", msgUUID, "StorePatientNote", testBC, plaintext,
		)
		if encErr != nil {
			return encErr
		}
		pub, pubErr := commandoutbox.NewTxOutboxPublisher(tx, commandoutbox.OutboxTable, commandoutbox.OutboxTopic, testLogger)
		if pubErr != nil {
			return pubErr
		}
		env := messaging.Envelope{
			Kind:        messaging.KindCommand,
			Scope:       messaging.ScopeInternal,
			Type:        "StorePatientNote",
			BC:          testBC,
			ContentType: messaging.ContentTypeJSON,
			Encryption:  messaging.EncryptionEntity,
			Enc:         encHdr,
		}
		return commandoutbox.PublishEnvelopeMessage(pub, topicSensitiveCmd, msgUUID, env, ct)
	})
	if err != nil {
		t.Fatalf("publish: %v", err)
	}

	waitFor(t, "message exhausted retries and reached DLQ", func() bool { return len(poisonMsgs()) == 1 })
	if attempts.Load() != 3 {
		t.Fatalf("expected 1 initial + 2 retries = 3 attempts, got %d", attempts.Load())
	}

	dlq := poisonMsgs()[0]
	if dlq.Metadata.Get(messaging.MetaEncryption) == "" || dlq.Metadata.Get(messaging.MetaEncryption) == string(messaging.EncryptionNone) {
		t.Fatalf("DLQ eventsalsa_encryption = %q, want non-none", dlq.Metadata.Get(messaging.MetaEncryption))
	}
	if bytes.Contains(dlq.Payload, []byte(secret)) {
		t.Fatal("CRITICAL: plaintext leaked into eventsalsa.poison DLQ payload!")
	}
}

// #39 Mixed none + encrypted: plaintext and encrypted messages share the same router and Decrypt middleware cleanly.
func TestCase39_MixedPlaintextAndEncrypted(t *testing.T) {
	resetDB(t)
	broker := newInMemBroker(t)
	decryptMW := commandoutbox.NewDecryptMiddleware(testEnv, testKeyStore, testPool)
	router := newRouter(t, broker, 1)
	fwdRouter := newForwarderRouter(t)
	attachForwarder(t, fwdRouter, broker, commandoutbox.OutboxTable, commandoutbox.OutboxOffsetsTable, uniqueGroup("fwd39"))

	var mu sync.Mutex
	seen := make(map[string]bool)
	router.AddConsumerHandler("sub_39", topicPlaceOrder, broker, func(msg *message.Message) error {
		var c cmdPayload
		if err := json.Unmarshal(msg.Payload, &c); err != nil {
			return failure.Permanent(err)
		}
		mu.Lock()
		seen[c.OrderID] = true
		mu.Unlock()
		return nil
	}).AddMiddleware(decryptMW)
	startRouter(t, router)
	startRouter(t, fwdRouter)

	// Plaintext message (EncryptionNone)
	err := pgx.BeginFunc(context.Background(), testExecPool, func(tx pgx.Tx) error {
		pub, pubErr := commandoutbox.NewTxOutboxPublisher(tx, commandoutbox.OutboxTable, commandoutbox.OutboxTopic, testLogger)
		if pubErr != nil {
			return pubErr
		}
		env := messaging.Envelope{
			Kind:        messaging.KindCommand,
			Scope:       messaging.ScopeInternal,
			Type:        "PlaceOrder",
			BC:          testBC,
			ContentType: messaging.ContentTypeJSON,
			Encryption:  messaging.EncryptionNone,
		}
		return commandoutbox.PublishEnvelopeMessage(pub, topicPlaceOrder, uuid.New().String(), env, []byte(`{"order_id":"plain-39"}`))
	})
	if err != nil {
		t.Fatalf("publish plaintext: %v", err)
	}

	// Encrypted message (EncryptionEntity)
	encUUID := uuid.New().String()
	err = pgx.BeginFunc(context.Background(), testExecPool, func(tx pgx.Tx) error {
		ct, encHdr, encErr := commandoutbox.EncryptPayload(
			context.Background(), testEnv, testKeyStore, tx,
			"order", "enc-39", encUUID, "PlaceOrder", testBC, []byte(`{"order_id":"enc-39"}`),
		)
		if encErr != nil {
			return encErr
		}
		pub, pubErr := commandoutbox.NewTxOutboxPublisher(tx, commandoutbox.OutboxTable, commandoutbox.OutboxTopic, testLogger)
		if pubErr != nil {
			return pubErr
		}
		env := messaging.Envelope{
			Kind:        messaging.KindCommand,
			Scope:       messaging.ScopeInternal,
			Type:        "PlaceOrder",
			BC:          testBC,
			ContentType: messaging.ContentTypeJSON,
			Encryption:  messaging.EncryptionEntity,
			Enc:         encHdr,
		}
		return commandoutbox.PublishEnvelopeMessage(pub, topicPlaceOrder, encUUID, env, ct)
	})
	if err != nil {
		t.Fatalf("publish encrypted: %v", err)
	}

	waitFor(t, "both plaintext and encrypted processed", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return seen["plain-39"] && seen["enc-39"]
	})
}

// #40 Runnable worker lifecycle: Worker wired with forwarder, Router, and consumer.Daemon processes a message and shuts down cleanly on ctx cancellation.
func TestCase40_RunnableWorkerLifecycle(t *testing.T) {
	resetDB(t)
	broker := newInMemBroker(t)
	router := newRouter(t, broker, 1)

	bus, err := command.NewBus()
	if err != nil {
		t.Fatalf("NewBus: %v", err)
	}
	var dispatched atomic.Int32
	command.MustRegister(bus, command.Func[placeOrderCmd](func(_ context.Context, _ placeOrderCmd) error {
		dispatched.Add(1)
		return nil
	}))
	router.AddConsumerHandler("sub_40", topicPlaceOrder, broker, func(msg *message.Message) error {
		var p cmdPayload
		if decErr := json.Unmarshal(msg.Payload, &p); decErr != nil {
			return failure.Permanent(decErr)
		}
		return bus.Dispatch(msg.Context(), placeOrderCmd{OrderID: p.OrderID})
	})

	reactor := funcTxReactor{
		name: "policy_40",
		fn: func(_ context.Context, tx pgx.Tx, ev store.PersistedEvent) error {
			pub, pubErr := commandoutbox.NewTxOutboxPublisher(tx, commandoutbox.OutboxTable, commandoutbox.OutboxTopic, testLogger)
			if pubErr != nil {
				return pubErr
			}
			env := messaging.Envelope{
				Kind:        messaging.KindCommand,
				Scope:       messaging.ScopeInternal,
				Type:        "PlaceOrder",
				BC:          testBC,
				ContentType: messaging.ContentTypeJSON,
				EventID:     ev.EventID.String(),
				Encryption:  messaging.EncryptionNone,
			}
			return commandoutbox.PublishEnvelopeMessage(pub, topicPlaceOrder, uuid.New().String(), env, []byte(`{"order_id":"ord-40"}`))
		},
	}

	sub, err := commandoutbox.NewOutboxSubscriber(testPool, commandoutbox.OutboxTable, commandoutbox.OutboxOffsetsTable, uniqueGroup("fwd40"), testPollInterval, testLogger)
	if err != nil {
		t.Fatalf("NewOutboxSubscriber: %v", err)
	}
	worker, err := commandoutbox.NewWorker(&commandoutbox.WorkerConfig{
		Router:         router,
		ForwarderSub:   sub,
		ForwarderPub:   broker,
		ForwarderTopic: commandoutbox.OutboxTopic,
		HandlerName:    uniqueGroup("worker_fwd40"),
		Daemon:         newConsumerDaemon(t, reactor),
		Logger:         testLogger,
	})
	if err != nil {
		t.Fatalf("NewWorker: %v", err)
	}

	workerCtx, stopWorker := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- worker.Run(workerCtx)
	}()

	readyCtx, readyCancel := context.WithTimeout(workerCtx, testWaitTimeout)
	defer readyCancel()
	if err = worker.WaitReady(readyCtx); err != nil {
		stopWorker()
		t.Fatalf("worker.WaitReady: %v", err)
	}

	appendTestEvent(t, "ord-40", "OrderPlaced", []byte(`{}`))
	waitFor(t, "worker processed event->outbox->command", func() bool {
		return dispatched.Load() == 1
	})

	stopWorker()
	select {
	case runErr := <-done:
		if runErr != nil {
			t.Fatalf("worker.Run returned error on clean shutdown: %v", runErr)
		}
	case <-time.After(testShutdownTimeout):
		t.Fatal("worker did not shut down cleanly within timeout")
	}
}
