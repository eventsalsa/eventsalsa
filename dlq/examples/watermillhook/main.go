// Command watermillhook demonstrates integrating eventsalsa.dev/dlq with
// Watermill consumer middleware (outermost DLQ capture, Retry with backoff and
// permanent-error skip, Recoverer) and redriving failed messages back onto a
// Watermill publisher with original headers preserved.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ThreeDotsLabs/watermill"
	"github.com/ThreeDotsLabs/watermill/message"
	"github.com/ThreeDotsLabs/watermill/message/router/middleware"
	"github.com/ThreeDotsLabs/watermill/pubsub/gochannel"
	"github.com/jackc/pgx/v5/pgxpool"

	"eventsalsa.dev/dlq"
	dlqmigrations "eventsalsa.dev/dlq/migrations"
	dlqpostgres "eventsalsa.dev/dlq/postgres"
)

const (
	ordersTopic       = "orders.events"
	dlqQueueName      = "orders_watermill_handler"
	handlerMaxRetries = 2
	redrivenFromHdr   = "dlq_redriven_from"
	correlationIDHdr  = "correlation_id"
	subjectIDHdr      = "subject_id"
)

type orderEvent struct {
	OrderID    string `json:"order_id"`
	TotalCents int64  `json:"total_cents"`
}

type processedRecord struct {
	OrderID       string
	CorrelationID string
	RedrivenFrom  string
}

type permanentError struct {
	err error
}

func (e *permanentError) Error() string { return e.err.Error() }
func (e *permanentError) Unwrap() error { return e.err }

func markPermanent(err error) error {
	if err == nil {
		return nil
	}
	return &permanentError{err: err}
}

func isPermanent(err error) bool {
	var p *permanentError
	return errors.As(err, &p)
}

type watermillEnvelopeMeta struct {
	Headers map[string]string `json:"headers,omitempty"`
	Topic   string            `json:"topic"`
}

func buildWatermillDLQEntry(orig *message.Message, queueName, fallbackTopic string, maxRetries int, cause error) (dlq.NewEntry, error) {
	topic := message.SubscribeTopicFromCtx(orig.Context())
	if topic == "" {
		topic = fallbackTopic
	}

	headers := make(map[string]string, len(orig.Metadata))
	for k, v := range orig.Metadata {
		headers[k] = v
	}

	metaBytes, err := json.Marshal(watermillEnvelopeMeta{
		Topic:   topic,
		Headers: headers,
	})
	if err != nil {
		return dlq.NewEntry{}, fmt.Errorf("marshal watermill metadata: %w", err)
	}

	errorClass := dlq.ErrorClassRetriesExhausted
	attempts := 1 + maxRetries
	if isPermanent(cause) {
		errorClass = dlq.ErrorClassPermanent
		attempts = 1
	}

	return dlq.NewEntry{
		Queue:          queueName,
		Source:         topic,
		OriginalID:     orig.UUID,
		IdempotencyKey: queueName + ":" + orig.UUID,
		SubjectID:      orig.Metadata.Get(subjectIDHdr),
		ErrorClass:     errorClass,
		ErrorMessage:   cause.Error(),
		Attempts:       attempts,
		Payload:        orig.Payload,
		Metadata:       metaBytes,
	}, nil
}

// newWatermillDLQMiddleware captures terminal handler failures into postgres.DLQ.
// Mount it outermost (before Retry and Recoverer) on each subscriber handler.
// Context cancellation and deadline expiry propagate so Watermill Nacks instead
// of poisoning messages during shutdown or timeouts.
func newWatermillDLQMiddleware(
	pool *pgxpool.Pool,
	q *dlqpostgres.DLQ,
	queueName, fallbackTopic string,
	maxRetries int,
) message.HandlerMiddleware {
	return func(next message.HandlerFunc) message.HandlerFunc {
		return func(orig *message.Message) ([]*message.Message, error) {
			msgs, err := next(orig)
			if err == nil {
				return msgs, nil
			}
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return nil, err
			}

			entry, buildErr := buildWatermillDLQEntry(orig, queueName, fallbackTopic, maxRetries, err)
			if buildErr != nil {
				return nil, fmt.Errorf("build dlq entry: %w", buildErr)
			}
			if _, recErr := q.Record(orig.Context(), pool, entry); recErr != nil {
				return nil, fmt.Errorf("record to dlq: %w", recErr)
			}
			return nil, nil
		}
	}
}

// newWatermillRedriver republishes an archived/active DLQ entry back onto its
// original Watermill topic, preserving original headers and tagging dlq_redriven_from.
func newWatermillRedriver(pub message.Publisher) dlq.Redriver {
	return dlq.RedriverFunc(func(_ context.Context, entry dlq.Entry) error {
		var meta watermillEnvelopeMeta
		if err := json.Unmarshal(entry.Metadata, &meta); err != nil {
			return fmt.Errorf("decode watermill metadata: %w", err)
		}
		if meta.Topic == "" {
			return errors.New("watermill metadata missing topic")
		}

		replayed := message.NewMessage(entry.OriginalID, entry.Payload)
		for k, v := range meta.Headers {
			replayed.Metadata.Set(k, v)
		}
		replayed.Metadata.Set(redrivenFromHdr, entry.ID.String())
		return pub.Publish(meta.Topic, replayed)
	})
}

type orderProcessor struct {
	processed      map[string]processedRecord
	mu             sync.Mutex
	downstreamDown atomic.Bool
}

func newOrderProcessor(downstreamDown bool) *orderProcessor {
	p := &orderProcessor{
		processed: make(map[string]processedRecord),
	}
	p.downstreamDown.Store(downstreamDown)
	return p
}

func (p *orderProcessor) handle(msg *message.Message) error {
	var ev orderEvent
	if err := json.Unmarshal(msg.Payload, &ev); err != nil {
		return markPermanent(fmt.Errorf("decode order event: %w", err))
	}
	if ev.OrderID == "" {
		return markPermanent(errors.New("order event missing order_id"))
	}
	if p.downstreamDown.Load() && ev.OrderID == "order-flaky" {
		return errors.New("downstream endpoint 503")
	}

	p.mu.Lock()
	p.processed[ev.OrderID] = processedRecord{
		OrderID:       ev.OrderID,
		CorrelationID: msg.Metadata.Get(correlationIDHdr),
		RedrivenFrom:  msg.Metadata.Get(redrivenFromHdr),
	}
	p.mu.Unlock()
	return nil
}

func (p *orderProcessor) snapshot() map[string]processedRecord {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make(map[string]processedRecord, len(p.processed))
	for k, v := range p.processed {
		out[k] = v
	}
	return out
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		return errors.New("DATABASE_URL environment variable is required")
	}

	q, err := dlqpostgres.New()
	if err != nil {
		return fmt.Errorf("new dlq: %w", err)
	}

	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return fmt.Errorf("connect postgres: %w", err)
	}
	defer pool.Close()

	cfg := dlqmigrations.DefaultConfig()
	ddl, err := dlqmigrations.SQL(&cfg)
	if err != nil {
		return fmt.Errorf("generate dlq schema: %w", err)
	}
	if _, execErr := pool.Exec(ctx, ddl); execErr != nil {
		return fmt.Errorf("apply dlq schema: %w", execErr)
	}

	_, err = runWorkflow(ctx, pool, q)
	return err
}

func runWorkflow(ctx context.Context, pool *pgxpool.Pool, q *dlqpostgres.DLQ) (map[string]processedRecord, error) {
	logger := watermill.NopLogger{}
	pubsub := gochannel.NewGoChannel(gochannel.Config{OutputChannelBuffer: 32}, logger)
	defer func() {
		//nolint:errcheck // Best-effort shutdown of in-process pubsub.
		_ = pubsub.Close()
	}()

	router, err := newConsumerRouter(logger, pool, q, pubsub, true)
	if err != nil {
		return nil, err
	}

	routerCtx, routerCancel := context.WithCancel(ctx)
	routerDone := make(chan error, 1)
	go func() {
		routerDone <- router.Run(routerCtx)
	}()
	defer func() {
		routerCancel()
		//nolint:errcheck // Router shutdown error is ignored after cancellation.
		_ = router.Close()
		if runErr := <-routerDone; runErr != nil && !errors.Is(runErr, context.Canceled) {
			log.Printf("watermill router shutdown: %v", runErr)
		}
	}()

	select {
	case <-router.Running():
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	if pubErr := publishSampleMessages(pubsub); pubErr != nil {
		return nil, pubErr
	}

	if waitErr := waitForInitialCapture(ctx, pool, q, router.processor); waitErr != nil {
		return nil, waitErr
	}

	if recErr := recoverEntries(ctx, pool, q, pubsub, router.processor); recErr != nil {
		return nil, recErr
	}
	return router.processor.snapshot(), nil
}

type wiredRouter struct {
	*message.Router
	processor *orderProcessor
}

func newConsumerRouter(
	logger watermill.LoggerAdapter,
	pool *pgxpool.Pool,
	q *dlqpostgres.DLQ,
	pubsub *gochannel.GoChannel,
	downstreamDown bool,
) (*wiredRouter, error) {
	router, err := message.NewRouter(message.RouterConfig{}, logger)
	if err != nil {
		return nil, fmt.Errorf("new router: %w", err)
	}

	processor := newOrderProcessor(downstreamDown)
	retryMW := middleware.Retry{
		MaxRetries:          handlerMaxRetries,
		InitialInterval:     10 * time.Millisecond,
		MaxInterval:         50 * time.Millisecond,
		Multiplier:          2,
		RandomizationFactor: 0.5,
		ShouldRetry: func(params middleware.RetryParams) bool {
			return params.Err != nil &&
				!errors.Is(params.Err, context.Canceled) &&
				!errors.Is(params.Err, context.DeadlineExceeded) &&
				!isPermanent(params.Err)
		},
	}

	handler := router.AddConsumerHandler(
		dlqQueueName,
		ordersTopic,
		pubsub,
		processor.handle,
	)
	// Mount outermost-first on the subscriber handler (never globally on the router).
	handler.AddMiddleware(
		newWatermillDLQMiddleware(pool, q, dlqQueueName, ordersTopic, handlerMaxRetries),
		retryMW.Middleware,
		middleware.Recoverer,
	)

	return &wiredRouter{Router: router, processor: processor}, nil
}

func waitForInitialCapture(ctx context.Context, pool *pgxpool.Pool, q *dlqpostgres.DLQ, processor *orderProcessor) error {
	if err := waitForCondition(ctx, 20*time.Second, func() (bool, error) {
		snap := processor.snapshot()
		if _, ok := snap["order-1"]; !ok {
			return false, nil
		}
		if _, ok := snap["order-2"]; !ok {
			return false, nil
		}
		entries, listErr := q.List(ctx, pool, dlq.ListFilter{Queue: dlqQueueName})
		if listErr != nil {
			return false, listErr
		}
		return len(entries) == 2, nil
	}); err != nil {
		return fmt.Errorf("wait for initial processing and dlq capture: %w", err)
	}
	return nil
}

func recoverEntries(
	ctx context.Context,
	pool *pgxpool.Pool,
	q *dlqpostgres.DLQ,
	pub message.Publisher,
	processor *orderProcessor,
) error {
	entries, err := q.List(ctx, pool, dlq.ListFilter{Queue: dlqQueueName})
	if err != nil {
		return fmt.Errorf("list dlq entries: %w", err)
	}
	flakyEntry, badEntry, err := classifyEntries(entries)
	if err != nil {
		return err
	}

	processor.downstreamDown.Store(false)
	redriven, err := q.Redrive(
		ctx,
		pool,
		flakyEntry.ID,
		newWatermillRedriver(pub),
		dlq.WithActor("ops-cli"),
		dlq.WithNote("downstream recovered"),
	)
	if err != nil {
		return fmt.Errorf("redrive flaky entry: %w", err)
	}
	fmt.Printf("Redriven %s with outcome %s\n", redriven.ID, redriven.Outcome)

	discarded, err := q.Discard(ctx, pool, badEntry.ID, dlq.DiscardOptions{
		Actor: "oncall",
		Note:  "malformed json",
	})
	if err != nil {
		return fmt.Errorf("discard bad entry: %w", err)
	}
	fmt.Printf("Discarded %s with outcome %s\n", discarded.ID, discarded.Outcome)

	if waitErr := waitForCondition(ctx, 10*time.Second, func() (bool, error) {
		_, ok := processor.snapshot()["order-flaky"]
		return ok, nil
	}); waitErr != nil {
		return fmt.Errorf("wait for redriven message delivery: %w", waitErr)
	}
	return nil
}

func publishSampleMessages(pub message.Publisher) error {
	samples := []struct {
		uuid    string
		subject string
		corrID  string
		payload string
	}{
		{"msg-1", "customer-1", "corr-1", `{"order_id":"order-1","total_cents":1500}`},
		{"msg-bad", "customer-bad", "corr-bad", `{not-json`},
		{"msg-flaky", "customer-flaky", "corr-flaky", `{"order_id":"order-flaky","total_cents":2900}`},
		{"msg-2", "customer-2", "corr-2", `{"order_id":"order-2","total_cents":4200}`},
	}

	for _, s := range samples {
		msg := message.NewMessage(s.uuid, []byte(s.payload))
		msg.Metadata.Set(subjectIDHdr, s.subject)
		msg.Metadata.Set(correlationIDHdr, s.corrID)
		if err := pub.Publish(ordersTopic, msg); err != nil {
			return fmt.Errorf("publish %s: %w", s.uuid, err)
		}
	}
	return nil
}

func classifyEntries(entries []dlq.Entry) (flaky, bad dlq.Entry, err error) {
	var hasFlaky, hasBad bool
	for i := range entries {
		switch entries[i].ErrorClass {
		case dlq.ErrorClassRetriesExhausted:
			flaky = entries[i]
			hasFlaky = true
		case dlq.ErrorClassPermanent:
			bad = entries[i]
			hasBad = true
		default:
			// Ignore other standard or custom ErrorClass values in this example.
		}
	}
	if !hasFlaky || !hasBad {
		return dlq.Entry{}, dlq.Entry{}, fmt.Errorf("expected both %s and %s entries, got %d entries", dlq.ErrorClassRetriesExhausted, dlq.ErrorClassPermanent, len(entries))
	}
	return flaky, bad, nil
}

func waitForCondition(ctx context.Context, timeout time.Duration, check func() (bool, error)) error {
	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()

	for {
		ok, err := check()
		if err != nil {
			return err
		}
		if ok {
			return nil
		}
		select {
		case <-waitCtx.Done():
			return waitCtx.Err()
		case <-ticker.C:
		}
	}
}
