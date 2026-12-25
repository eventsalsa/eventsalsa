package dispatcher

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"eventsalsa.dev/store"
)

const (
	defaultNotifyInitialBackoff = 1 * time.Second
	defaultNotifyMaxBackoff     = 30 * time.Second
)

type notifyListenerConn interface {
	Exec(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error)
	WaitForNotification(ctx context.Context) (*pgconn.Notification, error)
	Close(ctx context.Context) error
}

// NotifyDispatcher listens for PostgreSQL NOTIFY events and emits wakeup signals.
// It also performs a slower reconciliation poll so that instances still wake up if
// LISTEN/NOTIFY is unavailable or notifications are missed.
type NotifyDispatcher struct {
	querier  HeadQuerier
	logger   store.Logger
	db       txBeginner
	connStr  string
	channel  string
	wakeup   wakeupBroadcaster
	lastHead store.Cursor
	start    startGuard
}

// NewNotifyDispatcher constructs a LISTEN/NOTIFY-based dispatcher.
func NewNotifyDispatcher(connStr, channel string, db txBeginner, querier HeadQuerier, logger store.Logger) *NotifyDispatcher {
	return &NotifyDispatcher{
		connStr: connStr,
		channel: channel,
		querier: querier,
		db:      db,
		wakeup:  newWakeupBroadcaster(),
		logger:  normalizedLogger(logger),
	}
}

// Start begins the LISTEN/NOTIFY loop and blocks until ctx is canceled and the listener goroutine exits.
func (d *NotifyDispatcher) Start(ctx context.Context) error {
	if !d.start.tryStart() {
		return ErrAlreadyRunning
	}
	defer d.start.stop()

	if err := d.validate(); err != nil {
		return err
	}

	head, err := d.currentHead(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return fmt.Errorf("initialize notify dispatcher checkpoint: %w", err)
	}
	d.lastHead = head

	d.logger.Debug(ctx, "notify dispatcher started",
		"channel", d.channel,
		"last_transaction_id", d.lastHead.TransactionID,
		"last_position", d.lastHead.GlobalPosition)

	notifyCh := make(chan struct{}, 1)
	var wg sync.WaitGroup
	defer wg.Wait()
	if d.connStr != "" {
		wg.Add(1)
		go func() {
			defer wg.Done()
			d.listenNotify(ctx, notifyCh)
		}()
	} else {
		d.logger.Info(ctx, "notify dispatcher falling back to reconciliation polling", "reason", "empty connection string")
	}

	reconcileTicker := time.NewTicker(defaultNotifyPollFallback)
	defer reconcileTicker.Stop()

	for {
		select {
		case <-ctx.Done():
			d.logger.Debug(ctx, "notify dispatcher stopped")
			return nil
		case <-reconcileTicker.C:
			if err := d.reconcile(ctx); err != nil && ctx.Err() == nil {
				d.logger.Error(ctx, "notify dispatcher reconciliation failed", "error", err)
			}
		case <-notifyCh:
			if err := d.reconcile(ctx); err != nil && ctx.Err() == nil {
				d.logger.Error(ctx, "notify dispatcher notification reconciliation failed", "error", err)
			}
		}
	}
}

func (d *NotifyDispatcher) validate() error {
	if d.db == nil {
		return ErrNilDB
	}
	if d.querier == nil {
		return ErrNilQuerier
	}
	if d.channel == "" {
		return ErrEmptyChannel
	}
	return nil
}

// WakeupChan returns the wakeup channel shared with handler goroutines.
func (d *NotifyDispatcher) WakeupChan() <-chan struct{} {
	return d.wakeup.Channel()
}

func (d *NotifyDispatcher) currentHead(ctx context.Context) (store.Cursor, error) {
	tx, err := d.db.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return store.Cursor{}, err
	}
	defer func() {
		if rollbackErr := tx.Rollback(ctx); rollbackErr != nil && !errors.Is(rollbackErr, pgx.ErrTxClosed) {
			d.logger.Error(ctx, "notify dispatcher head rollback failed", "error", rollbackErr)
		}
	}()

	return d.querier.GetHead(ctx, tx)
}

func (d *NotifyDispatcher) reconcile(ctx context.Context) error {
	head, err := d.currentHead(ctx)
	if err != nil {
		return err
	}
	if !d.lastHead.Before(head) {
		return nil
	}

	d.lastHead = head
	d.signalWakeup()
	d.logger.Debug(ctx, "notify dispatcher detected new events",
		"last_transaction_id", d.lastHead.TransactionID,
		"last_position", d.lastHead.GlobalPosition)

	return nil
}

func (d *NotifyDispatcher) signalWakeup() {
	d.wakeup.Signal()
}

func (d *NotifyDispatcher) listenNotify(ctx context.Context, notifyCh chan<- struct{}) {
	d.listenNotifyWith(
		ctx,
		notifyCh,
		func(connectCtx context.Context, connStr string) (notifyListenerConn, error) {
			return pgx.Connect(connectCtx, connStr)
		},
		defaultNotifyInitialBackoff,
		defaultNotifyMaxBackoff,
		sleepWithContext,
	)
}

func sleepWithContext(ctx context.Context, d time.Duration) bool {
	if ctx.Err() != nil {
		return false
	}

	timer := time.NewTimer(d)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func (d *NotifyDispatcher) listenNotifyWith(
	ctx context.Context,
	notifyCh chan<- struct{},
	connect func(ctx context.Context, connStr string) (notifyListenerConn, error),
	initialBackoff, maxBackoff time.Duration,
	sleep func(ctx context.Context, d time.Duration) bool,
) {
	backoff := initialBackoff
	listenSQL := fmt.Sprintf("LISTEN %s", pgx.Identifier{d.channel}.Sanitize())

	for {
		if ctx.Err() != nil {
			return
		}

		conn, err := connect(ctx, d.connStr)
		if err != nil {
			d.logger.Error(ctx, "notify dispatcher listener connection failed", "error", err)
			if !sleep(ctx, backoff) {
				return
			}
			backoff = min(backoff*2, maxBackoff)
			continue
		}

		if _, err = conn.Exec(ctx, listenSQL); err != nil {
			d.logger.Error(ctx, "notify dispatcher listen failed", "channel", d.channel, "error", err)
			_ = conn.Close(ctx)
			if !sleep(ctx, backoff) {
				return
			}
			backoff = min(backoff*2, maxBackoff)
			continue
		}

		backoff = initialBackoff
		d.logger.Info(ctx, "notify dispatcher listening", "channel", d.channel)

		if !d.waitForNotifications(ctx, conn, notifyCh) {
			return
		}
	}
}

func (d *NotifyDispatcher) waitForNotifications(
	ctx context.Context,
	conn notifyListenerConn,
	notifyCh chan<- struct{},
) bool {
	for {
		notification, err := conn.WaitForNotification(ctx)
		if err != nil {
			_ = conn.Close(ctx)
			if ctx.Err() != nil {
				return false
			}
			d.logger.Error(ctx, "notify dispatcher connection lost", "error", err)
			return true
		}

		if notification != nil && notification.Channel == d.channel {
			select {
			case notifyCh <- struct{}{}:
			default:
				// Already has a pending signal, skip to avoid blocking.
			}
		}
	}
}
