package bootstrap

import (
	"context"
	"errors"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ThreeDotsLabs/watermill"
	"github.com/ThreeDotsLabs/watermill/message"
	"github.com/ThreeDotsLabs/watermill/message/router/middleware"
	"github.com/ThreeDotsLabs/watermill/pubsub/gochannel"
	"github.com/jackc/pgx/v5/pgxpool"

	orderingdomain "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/ordering/domain"
	orderingreactors "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/ordering/infra/reactors"
	orderingqueries "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/ordering/public/queries"
	paymentsreactors "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/payments/infra/reactors"
	"eventsalsa.dev/consumer"
	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/query"
	storepostgres "eventsalsa.dev/store/postgres"
)

type sampleRejectCmd struct{}

type permanentDecodeErr struct{ msg string }

func (e permanentDecodeErr) Error() string   { return e.msg }
func (permanentDecodeErr) IsPermanent() bool { return true }

func TestModuleIsolationBoundaries(t *testing.T) {
	t.Parallel()

	const base = "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/"
	rules := []struct {
		dir       string
		forbidden []string
	}{
		{
			dir: ".",
			forbidden: []string{
				"net/http",
				"eventsalsa.dev/choreo/diff",
				"eventsalsa.dev/choreo/trace",
				"eventsalsa.dev/choreo/viewer",
			},
		},
		{
			dir: filepath.Join("..", "internal", "ordering", "domain"),
			forbidden: []string{
				base + "ordering/infra",
				base + "ordering/public",
				base + "payments",
				"eventsalsa.dev/store",
				"eventsalsa.dev/snapshot",
				"eventsalsa.dev/consumer",
				"eventsalsa.dev/cqrs/command",
				"github.com/ThreeDotsLabs/watermill",
				"github.com/jackc/pgx",
				"google.golang.org/protobuf",
			},
		},
		{
			dir: filepath.Join("..", "internal", "ordering", "infra", "persistence"),
			forbidden: []string{
				base + "ordering/infra/projections",
				base + "ordering/infra/reactors",
				base + "ordering/infra/messaging",
				base + "ordering/infra/subscribers",
				base + "ordering/public/events",
				"github.com/ThreeDotsLabs/watermill",
				"google.golang.org/protobuf",
			},
		},
		{
			dir: filepath.Join("..", "internal", "payments", "infra", "persistence"),
			forbidden: []string{
				base + "payments/infra/reactors",
				base + "payments/infra/messaging",
				base + "payments/infra/subscribers",
				base + "payments/public/events",
				"github.com/ThreeDotsLabs/watermill",
				"google.golang.org/protobuf",
			},
		},
		{
			dir: filepath.Join("..", "internal", "delivery", "http"),
			forbidden: []string{
				base + "ordering/domain",
				base + "ordering/infra",
				base + "payments/domain",
				base + "payments/infra",
				"github.com/jackc/pgx",
				"eventsalsa.dev/choreo/trace",
				"eventsalsa.dev/choreo/diff",
				"eventsalsa.dev/choreo/viewer",
			},
		},
		{
			dir: filepath.Join("..", "internal", "ordering"),
			forbidden: []string{
				base + "payments/domain",
				base + "payments/infra",
				"eventsalsa.dev/choreo/trace",
				"eventsalsa.dev/choreo/diff",
				"eventsalsa.dev/choreo/viewer",
			},
		},
		{
			dir: filepath.Join("..", "internal", "payments", "domain"),
			forbidden: []string{
				base + "payments/infra",
				base + "payments/public",
				base + "ordering",
				"eventsalsa.dev/store",
				"eventsalsa.dev/snapshot",
				"eventsalsa.dev/consumer",
				"eventsalsa.dev/cqrs/command",
				"github.com/ThreeDotsLabs/watermill",
				"github.com/jackc/pgx",
				"google.golang.org/protobuf",
			},
		},
		{
			dir: filepath.Join("..", "internal", "payments"),
			forbidden: []string{
				base + "ordering/domain",
				base + "ordering/infra",
				"eventsalsa.dev/choreo/trace",
				"eventsalsa.dev/choreo/diff",
				"eventsalsa.dev/choreo/viewer",
			},
		},
	}

	fset := token.NewFileSet()
	for _, rule := range rules {
		walkErr := filepath.WalkDir(rule.dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") {
				return err
			}
			f, parseErr := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
			if parseErr != nil {
				return parseErr
			}
			for _, imp := range f.Imports {
				importPath := strings.Trim(imp.Path.Value, `"`)
				if importPath == "eventsalsa.dev/choreo" &&
					(strings.Contains(path, string(filepath.Separator)+"internal"+string(filepath.Separator)) ||
						rule.dir == ".") {
					t.Errorf("%s imports forbidden package %s", path, importPath)
				}
				for _, banned := range rule.forbidden {
					if strings.HasPrefix(importPath, banned) {
						t.Errorf("%s imports forbidden package %s", path, importPath)
					}
				}
			}
			return nil
		})
		if walkErr != nil {
			t.Fatalf("walk %s: %v", rule.dir, walkErr)
		}
	}
}

func TestRouterRoutesPermanentAndRejectedFailuresToPoisonWithoutRetry(t *testing.T) {
	t.Parallel()

	ps := gochannel.NewGoChannel(gochannel.Config{
		OutputChannelBuffer: 8,
		PreserveContext:     false,
	}, watermill.NopLogger{})
	t.Cleanup(func() {
		if err := ps.Close(); err != nil {
			t.Errorf("close pubsub: %v", err)
		}
	})

	poisonCh, err := ps.Subscribe(context.Background(), TopicPoison)
	if err != nil {
		t.Fatalf("subscribe poison: %v", err)
	}

	bus, err := command.NewBus()
	if err != nil {
		t.Fatalf("NewBus: %v", err)
	}
	var attempts atomic.Int32
	if regErr := command.Register(bus, command.Func[sampleRejectCmd](func(context.Context, sampleRejectCmd) error {
		attempts.Add(1)
		return command.Reject(errors.New("order already confirmed"))
	})); regErr != nil {
		t.Fatalf("Register: %v", regErr)
	}

	router, err := NewRouter(ps, watermill.NopLogger{})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}
	router.AddConsumerHandler("test_handler", "test.topic", ps, func(msg *message.Message) error {
		if string(msg.Payload) == "malformed" {
			return permanentDecodeErr{msg: "malformed proto"}
		}
		return bus.Dispatch(msg.Context(), sampleRejectCmd{})
	})

	runCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		if runErr := router.Run(runCtx); runErr != nil && runCtx.Err() == nil {
			t.Errorf("router.Run: %v", runErr)
		}
	}()
	select {
	case <-router.Running():
	case <-time.After(2 * time.Second):
		t.Fatal("router did not start")
	}

	m1 := message.NewMessage("m-1", []byte("reject"))
	if pubErr := ps.Publish("test.topic", m1); pubErr != nil {
		t.Fatalf("publish m-1: %v", pubErr)
	}
	m2 := message.NewMessage("m-2", []byte("malformed"))
	if pubErr := ps.Publish("test.topic", m2); pubErr != nil {
		t.Fatalf("publish m-2: %v", pubErr)
	}

	seen := map[string]bool{}
	for len(seen) < 2 {
		select {
		case pm := <-poisonCh:
			seen[pm.UUID] = true
			if pm.Metadata.Get(middleware.ReasonForPoisonedKey) == "" {
				t.Fatalf("missing ReasonForPoisonedKey on %s", pm.UUID)
			}
			pm.Ack()
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for poison messages; got %v", seen)
		}
	}
	if attempts.Load() != 1 {
		t.Fatalf("attempts = %d, want 1 (rejected command must not retry)", attempts.Load())
	}
}

func TestNewRelayConsumerDaemonValidation(t *testing.T) {
	t.Parallel()

	ps := gochannel.NewGoChannel(gochannel.Config{}, watermill.NopLogger{})
	defer func() { _ = ps.Close() }()

	if _, err := newRelayConsumerDaemon(nil); err == nil {
		t.Fatal("expected error for nil relayDaemonSpec")
	}
	if _, err := newRelayConsumerDaemon(&relayDaemonSpec{}); err == nil {
		t.Fatal("expected error for empty relayDaemonSpec")
	}

	orderingRelay, err := orderingreactors.NewEventRelay(ps)
	if err != nil {
		t.Fatalf("NewEventRelay ordering: %v", err)
	}
	orderingPoison := orderingreactors.NewPoisonHandler(ps, TopicPoison)

	paymentsRelay, err := paymentsreactors.NewEventRelay(ps)
	if err != nil {
		t.Fatalf("NewEventRelay payments: %v", err)
	}
	paymentsPoison := paymentsreactors.NewPoisonHandler(ps, TopicPoison)

	constructors := []struct {
		name    string
		fn      func(*pgxpool.Pool, *storepostgres.Store, consumer.Reactor, consumer.PoisonHandler) (*consumer.Daemon, error)
		reactor consumer.Reactor
		poison  consumer.PoisonHandler
	}{
		{name: "ordering", fn: NewOrderingConsumerDaemon, reactor: orderingRelay, poison: orderingPoison},
		{name: "payments", fn: NewPaymentsConsumerDaemon, reactor: paymentsRelay, poison: paymentsPoison},
	}

	for _, tc := range constructors {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if _, err := tc.fn(nil, new(storepostgres.Store), tc.reactor, tc.poison); err == nil {
				t.Fatal("expected error for nil pool")
			}
			if _, err := tc.fn(new(pgxpool.Pool), nil, tc.reactor, tc.poison); err == nil {
				t.Fatal("expected error for nil eventStore")
			}
			if _, err := tc.fn(new(pgxpool.Pool), new(storepostgres.Store), nil, tc.poison); err == nil {
				t.Fatal("expected error for nil reactor")
			}
			if _, err := tc.fn(new(pgxpool.Pool), new(storepostgres.Store), tc.reactor, nil); err == nil {
				t.Fatal("expected error for nil poisonHandler")
			}

			daemon, err := tc.fn(new(pgxpool.Pool), new(storepostgres.Store), tc.reactor, tc.poison)
			if err != nil {
				t.Fatalf("unexpected error constructing daemon: %v", err)
			}
			if daemon == nil {
				t.Fatal("expected non-nil consumer daemon")
			}
		})
	}
}

func TestCommandBusClassifierAndGuards(t *testing.T) {
	t.Parallel()

	bus, err := newCommandBus()
	if err != nil {
		t.Fatalf("newCommandBus: %v", err)
	}
	qBus, err := NewOrderingQueryBus(nil)
	if err != nil {
		t.Fatalf("NewOrderingQueryBus: %v", err)
	}

	type innerCmd struct{}
	type outerCmd struct {
		mode string
	}

	if regErr := command.Register(bus, command.Func[innerCmd](func(context.Context, innerCmd) error {
		return nil
	})); regErr != nil {
		t.Fatalf("Register innerCmd: %v", regErr)
	}
	if regErr := command.Register(bus, command.Func[outerCmd](func(ctx context.Context, cmd outerCmd) error {
		switch cmd.mode {
		case "reject":
			return orderingdomain.ErrEmptyOrder
		case "fault":
			return errors.New("transient infra failure")
		case "nested":
			return bus.Dispatch(ctx, innerCmd{})
		case "query":
			_, qErr := query.Execute[*orderingqueries.OrderSummary](ctx, qBus, &orderingqueries.GetOrderSummary{OrderId: "ord-1"})
			return qErr
		default:
			return nil
		}
	})); regErr != nil {
		t.Fatalf("Register outerCmd: %v", regErr)
	}

	if got := bus.Dispatch(context.Background(), outerCmd{mode: "reject"}); !command.IsRejected(got) || !errors.Is(got, orderingdomain.ErrEmptyOrder) {
		t.Fatalf("reject err = %v, want classified ErrEmptyOrder", got)
	}
	if got := bus.Dispatch(context.Background(), outerCmd{mode: "fault"}); got == nil || command.IsRejected(got) {
		t.Fatalf("fault err = %v, want non-rejected infrastructure error", got)
	}
	if got := bus.Dispatch(context.Background(), outerCmd{mode: "nested"}); !errors.Is(got, command.ErrNestedCommand) {
		t.Fatalf("nested err = %v, want command.ErrNestedCommand", got)
	}
	if got := bus.Dispatch(context.Background(), outerCmd{mode: "query"}); !errors.Is(got, query.ErrQueryInCommand) {
		t.Fatalf("query-in-command err = %v, want query.ErrQueryInCommand", got)
	}
}

func TestRouterSkipsRetryOnContextCancellation(t *testing.T) {
	t.Parallel()

	ps := gochannel.NewGoChannel(gochannel.Config{
		OutputChannelBuffer: 8,
		PreserveContext:     false,
	}, watermill.NopLogger{})
	t.Cleanup(func() {
		if err := ps.Close(); err != nil {
			t.Errorf("close pubsub: %v", err)
		}
	})

	poisonCh, err := ps.Subscribe(context.Background(), TopicPoison)
	if err != nil {
		t.Fatalf("subscribe poison: %v", err)
	}
	router, err := NewRouter(ps, watermill.NopLogger{})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}
	var canceledAttempts, deadlineAttempts atomic.Int32
	router.AddConsumerHandler("cancel_handler", "test.cancel", ps, func(msg *message.Message) error {
		if string(msg.Payload) == "deadline" {
			deadlineAttempts.Add(1)
			return context.DeadlineExceeded
		}
		canceledAttempts.Add(1)
		return context.Canceled
	})

	runCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		if runErr := router.Run(runCtx); runErr != nil && runCtx.Err() == nil {
			t.Errorf("router.Run: %v", runErr)
		}
	}()
	select {
	case <-router.Running():
	case <-time.After(2 * time.Second):
		t.Fatal("router did not start")
	}

	if pubErr := ps.Publish("test.cancel", message.NewMessage("c-1", []byte("canceled"))); pubErr != nil {
		t.Fatalf("publish c-1: %v", pubErr)
	}
	if pubErr := ps.Publish("test.cancel", message.NewMessage("c-2", []byte("deadline"))); pubErr != nil {
		t.Fatalf("publish c-2: %v", pubErr)
	}

	seen := map[string]bool{}
	for len(seen) < 2 {
		select {
		case pm := <-poisonCh:
			seen[pm.UUID] = true
			pm.Ack()
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for canceled poison messages; got %v", seen)
		}
	}
	if canceledAttempts.Load() != 1 || deadlineAttempts.Load() != 1 {
		t.Fatalf("attempts = (canceled:%d, deadline:%d), want (1, 1)", canceledAttempts.Load(), deadlineAttempts.Load())
	}
}
