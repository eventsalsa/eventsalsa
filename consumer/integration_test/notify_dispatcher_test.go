//go:build integration

package integration_test

import (
	"context"
	"sync"
	"testing"
	"time"

	storepostgres "eventsalsa.dev/store/postgres"

	"eventsalsa.dev/consumer/dispatcher"
)

type notifyLogEntry struct {
	level   string
	msg     string
	keyvals []any
}

type capturingNotifyLogger struct {
	mu            sync.Mutex
	entries       []notifyLogEntry
	listeningCh   chan struct{}
	listeningOnce sync.Once
}

func newCapturingNotifyLogger() *capturingNotifyLogger {
	return &capturingNotifyLogger{
		listeningCh: make(chan struct{}),
	}
}

func (l *capturingNotifyLogger) Debug(_ context.Context, msg string, keyvals ...any) {
	l.record("debug", msg, keyvals)
}

func (l *capturingNotifyLogger) Info(_ context.Context, msg string, keyvals ...any) {
	l.record("info", msg, keyvals)
	if msg == "notify dispatcher listening" {
		l.listeningOnce.Do(func() {
			close(l.listeningCh)
		})
	}
}

func (l *capturingNotifyLogger) Error(_ context.Context, msg string, keyvals ...any) {
	l.record("error", msg, keyvals)
}

func (l *capturingNotifyLogger) record(level, msg string, keyvals []any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	copied := append([]any(nil), keyvals...)
	l.entries = append(l.entries, notifyLogEntry{level: level, msg: msg, keyvals: copied})
}

func (l *capturingNotifyLogger) errorEntries() []notifyLogEntry {
	l.mu.Lock()
	defer l.mu.Unlock()
	var errs []notifyLogEntry
	for _, entry := range l.entries {
		if entry.level == "error" {
			errs = append(errs, entry)
		}
	}
	return errs
}

func TestNotifyDispatcher_QuotedChannels(t *testing.T) {
	tests := []struct {
		name      string
		channel   string
		wantQuery string
	}{
		{
			name:      "mixed_case",
			channel:   "OrderEvents",
			wantQuery: `LISTEN "OrderEvents"`,
		},
		{
			name:      "hyphenated",
			channel:   "order-events",
			wantQuery: `LISTEN "order-events"`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			db := openTestDB(t)
			defer db.Close()
			setupSchema(t, db)
			defer cleanupTables(t, db)

			eventStore := storepostgres.NewStore(storepostgres.NewStoreConfig(
				storepostgres.WithNotifyChannel(tc.channel),
			))
			logger := newCapturingNotifyLogger()
			d := dispatcher.NewNotifyDispatcher(testPostgresConnStr(), tc.channel, db, eventStore, logger)

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			startTime := time.Now()
			done := make(chan error, 1)
			go func() {
				done <- d.Start(ctx)
			}()

			select {
			case <-logger.listeningCh:
			case <-time.After(5 * time.Second):
				cancel()
				<-done
				t.Fatalf("timed out waiting for LISTEN on %q; errors=%v", tc.channel, logger.errorEntries())
			}

			// Verify the quoted LISTEN statement is active on the listener backend.
			var activeQuery string
			waitForErr(t, 2*time.Second, func() error {
				return db.QueryRow(context.Background(), `
					SELECT query FROM pg_stat_activity
					WHERE query = $1 AND pid <> pg_backend_pid()
					LIMIT 1
				`, tc.wantQuery).Scan(&activeQuery)
			})

			// Guard against the 1s reconciliation ticker masking a missed NOTIFY wakeup.
			if elapsed := time.Since(startTime); elapsed >= 500*time.Millisecond {
				t.Fatalf("listener startup took %s; too close to reconciliation fallback interval", elapsed)
			}

			wakeupCh := d.WakeupChan()
			appendStart := time.Now()
			appendTestEvents(t, db, eventStore, 1, "Order")

			select {
			case <-wakeupCh:
				if sinceStart := time.Since(startTime); sinceStart >= 900*time.Millisecond {
					t.Fatalf("wakeup occurred at %s after start; expected NOTIFY before reconciliation ticker", sinceStart)
				}
			case <-time.After(400 * time.Millisecond):
				t.Fatalf("timed out after %s waiting for NOTIFY wakeup on %q; errors=%v",
					time.Since(appendStart), tc.channel, logger.errorEntries())
			}

			cancel()
			select {
			case err := <-done:
				if err != nil {
					t.Fatalf("Start() error = %v", err)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("NotifyDispatcher.Start did not stop after cancellation")
			}

			if errs := logger.errorEntries(); len(errs) > 0 {
				t.Fatalf("unexpected notify dispatcher errors for channel %q: %+v", tc.channel, errs)
			}
		})
	}
}
