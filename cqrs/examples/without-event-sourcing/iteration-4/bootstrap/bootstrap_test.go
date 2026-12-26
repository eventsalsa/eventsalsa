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

	"eventsalsa.dev/cqrs/command"
	orderingdomain "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/domain"
)

type sampleRejectCmd struct{}

type permanentDecodeErr struct{ msg string }

func (e permanentDecodeErr) Error() string   { return e.msg }
func (permanentDecodeErr) IsPermanent() bool { return true }

func TestModuleIsolationBoundaries(t *testing.T) {
	t.Parallel()

	const base = "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/"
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
				"github.com/ThreeDotsLabs/watermill",
				"github.com/jackc/pgx",
				"google.golang.org/protobuf",
			},
		},
		{
			dir: filepath.Join("..", "internal", "ordering"),
			forbidden: []string{
				base + "payments/domain",
				base + "payments/infra",
			},
		},
		{
			dir: filepath.Join("..", "internal", "payments", "domain"),
			forbidden: []string{
				base + "payments/infra",
				base + "payments/public",
				base + "ordering",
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

	router, err := NewRouter(watermill.NopLogger{})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}
	subMWs, err := SubscriberMiddlewares(ps, watermill.NopLogger{})
	if err != nil {
		t.Fatalf("SubscriberMiddlewares: %v", err)
	}
	router.AddConsumerHandler("test_handler", "test.topic", ps, func(msg *message.Message) error {
		if string(msg.Payload) == "malformed" {
			return permanentDecodeErr{msg: "malformed proto"}
		}
		return bus.Dispatch(msg.Context(), sampleRejectCmd{})
	}).AddMiddleware(subMWs...)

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

func TestNewCommandBus_ClassifiesAndReturnsRejectionsByDefault(t *testing.T) {
	t.Parallel()

	bus, err := newCommandBus(classifyOrderingError)
	if err != nil {
		t.Fatalf("newCommandBus: %v", err)
	}
	if regErr := command.Register(bus, command.Func[sampleRejectCmd](func(context.Context, sampleRejectCmd) error {
		return orderingdomain.ErrAlreadyCanceled
	})); regErr != nil {
		t.Fatalf("Register: %v", regErr)
	}

	got := bus.Dispatch(context.Background(), sampleRejectCmd{})
	if !errors.Is(got, orderingdomain.ErrAlreadyCanceled) || !command.IsRejected(got) {
		t.Fatalf("Dispatch = %v, want rejected ErrAlreadyCanceled", got)
	}
}

func TestShouldRetrySubscriberError_ExemptsContextAndPermanent(t *testing.T) {
	t.Parallel()

	for _, nonRetryable := range []error{
		context.Canceled,
		context.DeadlineExceeded,
		command.Reject(errors.New("rejected")),
		permanentDecodeErr{msg: "permanent"},
	} {
		if shouldRetrySubscriberError(nonRetryable) {
			t.Errorf("shouldRetrySubscriberError(%v) = true, want false", nonRetryable)
		}
	}
	if !shouldRetrySubscriberError(errors.New("transient")) {
		t.Error("shouldRetrySubscriberError(transient) = false, want true")
	}
}
