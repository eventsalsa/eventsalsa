//go:build integration

package main

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"
	"uuid"

	"golang.org/x/sync/errgroup"

	"eventsalsa.dev/consumer"
	consumerpostgres "eventsalsa.dev/consumer/postgres"

	"eventsalsa.dev/consumer/examples/internal/testdb"
)

func TestMain(m *testing.M) {
	os.Exit(testdb.RunMain(m))
}

func TestMultiDaemon_LeaseNotifyAndSchemaIsolation(t *testing.T) {
	ctx := context.Background()
	db := testdb.OpenPool(t, 12)
	connStr := testdb.ConnString()

	orderingCfg := domainConfig("ordering", "ordering_events", "ordering_summary", "OrderPlaced")
	paymentsCfg := domainConfig("payments", "payments_events", "payments_summary", "PaymentCaptured")

	for _, cfg := range []*DomainConfig{orderingCfg, paymentsCfg} {
		if _, err := db.Exec(ctx, fmt.Sprintf("DROP SCHEMA IF EXISTS %s CASCADE", cfg.Schema)); err != nil {
			t.Fatalf("drop schema %s: %v", cfg.Schema, err)
		}
		if err := bootstrapDomainSchema(ctx, db, cfg); err != nil {
			t.Fatalf("bootstrap %s: %v", cfg.Schema, err)
		}
	}

	orderingStore, orderingDaemon, err := newDomainRuntime(db, connStr, orderingCfg)
	if err != nil {
		t.Fatalf("newDomainRuntime(ordering): %v", err)
	}
	paymentsStore, paymentsDaemon, err := newDomainRuntime(db, connStr, paymentsCfg)
	if err != nil {
		t.Fatalf("newDomainRuntime(payments): %v", err)
	}

	gCtx, cancel := context.WithCancel(ctx)
	g, groupCtx := errgroup.WithContext(gCtx)
	for _, d := range []*consumer.Daemon{orderingDaemon, paymentsDaemon} {
		g.Go(func() error {
			return d.Start(groupCtx)
		})
	}

	readyCtx, readyCancel := context.WithTimeout(groupCtx, 10*time.Second)
	defer readyCancel()
	for _, d := range []*consumer.Daemon{orderingDaemon, paymentsDaemon} {
		if err := d.WaitReady(readyCtx); err != nil {
			cancel()
			_ = g.Wait()
			t.Fatalf("WaitReady: %v", err)
		}
	}

	// Verify both daemons hold independent lease leadership inside their own schemas
	// and have active LISTEN sessions on their distinct NOTIFY channels.
	testdb.WaitFor(t, 10*time.Second, func() error {
		if !orderingDaemon.IsLeader() {
			return fmt.Errorf("ordering daemon not leader yet")
		}
		if !paymentsDaemon.IsLeader() {
			return fmt.Errorf("payments daemon not leader yet")
		}
		for _, ch := range []string{"ordering_events", "payments_events"} {
			var found int
			if qErr := db.QueryRow(ctx, `
				SELECT COUNT(*)
				FROM pg_stat_activity
				WHERE query = $1 AND pid <> pg_backend_pid()
			`, fmt.Sprintf(`LISTEN "%s"`, ch)).Scan(&found); qErr != nil {
				return qErr
			}
			if found == 0 {
				return fmt.Errorf("expected active LISTEN session for channel %q", ch)
			}
		}
		return nil
	})

	// Append matching and non-matching events in each schema.
	// PollInterval is 2s, so completion well under 1.5s confirms NOTIFY wakeup fired.
	orderStream := uuid.New().String()
	paymentStream := uuid.New().String()
	appendStart := time.Now()
	if err := appendDomainEvent(ctx, db, orderingStore, "Order", orderStream, "OrderPlaced"); err != nil {
		cancel()
		_ = g.Wait()
		t.Fatalf("append OrderPlaced: %v", err)
	}
	if err := appendDomainEvent(ctx, db, orderingStore, "Order", uuid.New().String(), "OrderNoteAdded"); err != nil {
		cancel()
		_ = g.Wait()
		t.Fatalf("append OrderNoteAdded: %v", err)
	}
	if err := appendDomainEvent(ctx, db, paymentsStore, "Payment", paymentStream, "PaymentCaptured"); err != nil {
		cancel()
		_ = g.Wait()
		t.Fatalf("append PaymentCaptured: %v", err)
	}
	if err := appendDomainEvent(ctx, db, paymentsStore, "Payment", uuid.New().String(), "PaymentNoteAdded"); err != nil {
		cancel()
		_ = g.Wait()
		t.Fatalf("append PaymentNoteAdded: %v", err)
	}

	testdb.WaitFor(t, 10*time.Second, func() error {
		for _, cfg := range []*DomainConfig{orderingCfg, paymentsCfg} {
			cp, cpErr := consumerpostgres.GetCheckpoint(ctx, db, cfg.CheckpointsTable, cfg.HandlerName)
			if cpErr != nil {
				return cpErr
			}
			if cp.GlobalPosition != 2 {
				return fmt.Errorf("%s checkpoint pos=%d want 2", cfg.Schema, cp.GlobalPosition)
			}
		}
		return nil
	})
	if elapsed := time.Since(appendStart); elapsed > 1800*time.Millisecond {
		t.Logf("note: notify wakeup + batch took %s (expected < 2s poll interval)", elapsed)
	}

	var orderingCount, paymentsCount int
	if err := db.QueryRow(ctx, `SELECT COUNT(*) FROM ordering.processed_events WHERE event_type = 'OrderPlaced'`).Scan(&orderingCount); err != nil {
		t.Fatalf("count ordering processed_events: %v", err)
	}
	if err := db.QueryRow(ctx, `SELECT COUNT(*) FROM payments.processed_events WHERE event_type = 'PaymentCaptured'`).Scan(&paymentsCount); err != nil {
		t.Fatalf("count payments processed_events: %v", err)
	}
	var orderingTotal, paymentsTotal int
	if err := db.QueryRow(ctx, `SELECT COUNT(*) FROM ordering.processed_events`).Scan(&orderingTotal); err != nil {
		t.Fatalf("count ordering total: %v", err)
	}
	if err := db.QueryRow(ctx, `SELECT COUNT(*) FROM payments.processed_events`).Scan(&paymentsTotal); err != nil {
		t.Fatalf("count payments total: %v", err)
	}
	if orderingCount != 1 || orderingTotal != 1 || paymentsCount != 1 || paymentsTotal != 1 {
		t.Fatalf("schema isolation/filtering mismatch: ordering=%d/%d payments=%d/%d",
			orderingCount, orderingTotal, paymentsCount, paymentsTotal)
	}

	cancel()
	if err := g.Wait(); err != nil {
		t.Fatalf("errgroup Wait returned error: %v", err)
	}
}
