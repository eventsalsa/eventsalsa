//go:build integration

package main

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"
	"uuid"

	"eventsalsa.dev/store"
	storepostgres "eventsalsa.dev/store/postgres"

	consumerpostgres "eventsalsa.dev/consumer/postgres"

	"eventsalsa.dev/consumer/examples/internal/testdb"
)

func TestMain(m *testing.M) {
	os.Exit(testdb.RunMain(m))
}

func TestBasicProjections_WaitReadyAndFilters(t *testing.T) {
	ctx := context.Background()
	db := testdb.OpenPool(t, 8)
	if err := bootstrapSchema(ctx, db); err != nil {
		t.Fatalf("bootstrap schema: %v", err)
	}

	// Clean tables for deterministic reruns against external PostgreSQL.
	if _, err := db.Exec(ctx, `
		TRUNCATE events, stream_heads, consumer_assignments, consumer_leader_leases,
			consumer_instances, consumer_checkpoints, order_summaries, event_type_counts
	`); err != nil {
		t.Fatalf("truncate tables: %v", err)
	}

	eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
	daemon, err := newBasicDaemon(db, eventStore)
	if err != nil {
		t.Fatalf("newBasicDaemon: %v", err)
	}

	daemonCtx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() {
		done <- daemon.Start(daemonCtx)
	}()

	readyCtx, readyCancel := context.WithTimeout(ctx, 10*time.Second)
	defer readyCancel()
	if err := daemon.WaitReady(readyCtx); err != nil {
		cancel()
		<-done
		t.Fatalf("WaitReady: %v", err)
	}

	orderID := "ord-" + uuid.New().String()[:8]
	if err := seedSampleEvents(ctx, db, eventStore, orderID); err != nil {
		cancel()
		<-done
		t.Fatalf("seedSampleEvents: %v", err)
	}

	var wantHead store.Cursor
	tx, err := db.Begin(ctx)
	if err != nil {
		cancel()
		<-done
		t.Fatalf("begin head tx: %v", err)
	}
	wantHead, err = eventStore.GetHead(ctx, tx)
	_ = tx.Rollback(ctx)
	if err != nil {
		cancel()
		<-done
		t.Fatalf("GetHead: %v", err)
	}

	// Both checkpoints must advance to the unscoped head cursor even though
	// CustomerRegistered and OrderCancelled are filtered out.
	testdb.WaitFor(t, 10*time.Second, func() error {
		for _, handlerName := range []string{"order_summary_tx", "event_type_counter_tx_batch"} {
			cp, cpErr := consumerpostgres.GetCheckpoint(ctx, db, consumerpostgres.DefaultCheckpointsTable, handlerName)
			if cpErr != nil {
				return cpErr
			}
			if cp != wantHead {
				return fmt.Errorf("%s checkpoint=%+v want %+v", handlerName, cp, wantHead)
			}
		}
		return nil
	})

	var status, tracking string
	var totalCents, lastVersion int64
	if err := db.QueryRow(ctx, `
		SELECT status, total_cents, tracking_num, last_version
		FROM order_summaries
		WHERE order_id = $1
	`, orderID).Scan(&status, &totalCents, &tracking, &lastVersion); err != nil {
		cancel()
		<-done
		t.Fatalf("query order_summaries: %v", err)
	}
	if status != "cancelled" || tracking != "TRK-1001" || lastVersion != 3 {
		t.Fatalf("order summary mismatch: status=%q total=%d tracking=%q version=%d",
			status, totalCents, tracking, lastVersion)
	}

	var placedCount, shippedCount, cancelledCount int64
	if err := db.QueryRow(ctx, `SELECT total_count FROM event_type_counts WHERE event_type = $1`, eventPlaced).Scan(&placedCount); err != nil {
		t.Fatalf("query placed count: %v", err)
	}
	if err := db.QueryRow(ctx, `SELECT total_count FROM event_type_counts WHERE event_type = $1`, eventShipped).Scan(&shippedCount); err != nil {
		t.Fatalf("query shipped count: %v", err)
	}
	if err := db.QueryRow(ctx, `SELECT COALESCE(SUM(total_count), 0) FROM event_type_counts WHERE event_type = $1`, eventCancelled).Scan(&cancelledCount); err != nil {
		t.Fatalf("query cancelled count: %v", err)
	}
	if placedCount != 1 || shippedCount != 1 || cancelledCount != 0 {
		t.Fatalf("event_type_counts mismatch: placed=%d shipped=%d cancelled=%d",
			placedCount, shippedCount, cancelledCount)
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("daemon exited with error: %v", err)
	}
}
