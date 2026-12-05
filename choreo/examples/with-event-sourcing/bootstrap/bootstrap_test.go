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

	"eventsalsa.dev/choreo"
	orderingevents "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/ordering/public/events"
	"eventsalsa.dev/consumer"
	"eventsalsa.dev/cqrs/command"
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
				if importPath == "eventsalsa.dev/choreo" && strings.Contains(path, string(filepath.Separator)+"internal"+string(filepath.Separator)) {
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

	poisonCh, err := ps.Subscribe(context.Background(), topicPoison)
	if err != nil {
		t.Fatalf("subscribe poison: %v", err)
	}

	bus, err := command.NewBus(command.WithPassthroughErrors())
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

	router, err := NewRouter(ps, watermill.NopLogger{}, nil)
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

	constructors := []struct {
		name string
		fn   func(*pgxpool.Pool, *storepostgres.Store, message.Publisher, *choreo.Recorder) (*consumer.Daemon, error)
	}{
		{name: "ordering", fn: newOrderingConsumerDaemon},
		{name: "payments", fn: newPaymentsConsumerDaemon},
	}

	for _, tc := range constructors {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if _, err := tc.fn(nil, new(storepostgres.Store), ps, nil); err == nil {
				t.Fatal("expected error for nil pool")
			}
			if _, err := tc.fn(new(pgxpool.Pool), nil, ps, nil); err == nil {
				t.Fatal("expected error for nil eventStore")
			}
			if _, err := tc.fn(new(pgxpool.Pool), new(storepostgres.Store), nil, nil); err == nil {
				t.Fatal("expected error for nil publisher")
			}

			daemon, err := tc.fn(new(pgxpool.Pool), new(storepostgres.Store), ps, nil)
			if err != nil {
				t.Fatalf("unexpected error constructing daemon: %v", err)
			}
			if daemon == nil {
				t.Fatal("expected non-nil consumer daemon")
			}
		})
	}
}

func TestWatermillChoreoBridgePropagatesTraceMetadataAndPolicy(t *testing.T) {
	t.Parallel()

	rec := choreo.NewRecorder()
	ps := gochannel.NewGoChannel(gochannel.Config{
		OutputChannelBuffer: 4,
		PreserveContext:     false,
	}, watermill.NopLogger{})
	t.Cleanup(func() {
		if err := ps.Close(); err != nil {
			t.Errorf("close pubsub: %v", err)
		}
	})

	router, err := NewRouter(ps, watermill.NopLogger{}, rec)
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}
	done := make(chan choreo.TraceState, 1)
	router.AddConsumerHandler(
		"payments_order_placed",
		orderingevents.OrderPlacedTopic,
		ps,
		func(msg *message.Message) error {
			if st, ok := choreo.TraceStateFromContext(msg.Context()); ok {
				done <- st
			}
			return nil
		},
	)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		if runErr := router.Run(ctx); runErr != nil && ctx.Err() == nil {
			t.Errorf("router.Run: %v", runErr)
		}
	}()
	select {
	case <-router.Running():
	case <-time.After(2 * time.Second):
		t.Fatal("router did not start")
	}

	pub := wrapWatermillPublisher(rec, "ordering", ps)
	evCtx, _ := rec.BoundedContext("ordering").RecordStepCtx(
		choreo.WithFlowKey(ctx, "bridge-unit"),
		&choreo.Step{Kind: choreo.KindEvent, Name: "OrderPlaced"},
	)
	msg := message.NewMessage("msg-1", []byte(`{}`))
	msg.SetContext(evCtx)
	if pubErr := pub.Publish(orderingevents.OrderPlacedTopic, msg); pubErr != nil {
		t.Fatalf("Publish: %v", pubErr)
	}

	select {
	case st := <-done:
		if st.FlowKey != "bridge-unit" || st.TraceID == "" || st.CurrentStepID == "" {
			t.Fatalf("incomplete propagated TraceState: %+v", st)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for bridged message")
	}

	snap, err := rec.Compile()
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	if len(snap.Nodes) != 5 {
		t.Fatalf("expected 5 nodes (event -> outbound-acl -> integration-event -> inbound-acl -> policy), got %+v", snap.Nodes)
	}
	var sawOutbound, sawIntegration, sawInbound bool
	for _, n := range snap.Nodes {
		switch n.BoundaryRole {
		case choreo.BoundaryOutboundACL:
			sawOutbound = true
		case choreo.BoundaryIntegrationEvent:
			sawIntegration = true
		case choreo.BoundaryInboundACL:
			sawInbound = true
		default:
		}
	}
	if !sawOutbound || !sawIntegration || !sawInbound {
		t.Fatalf("expected outbound-acl, integration-event, and inbound-acl nodes, got %+v", snap.Nodes)
	}
}
