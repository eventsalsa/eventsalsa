//go:build integration

package main

import (
	"context"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5/pgxpool"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"

	"eventsalsa.dev/store"
	v1 "eventsalsa.dev/store/examples/eventmap-codegen/domain/user/events/v1"
	v2 "eventsalsa.dev/store/examples/eventmap-codegen/domain/user/events/v2"
	"eventsalsa.dev/store/examples/eventmap-codegen/infra/codec"
	"eventsalsa.dev/store/examples/eventmap-codegen/infra/persistence"
	"eventsalsa.dev/store/migrations"
	"eventsalsa.dev/store/postgres"
)

func TestEventmapCodegenExample_PostgresIntegration(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()

	pgContainer, err := tcpostgres.Run(ctx,
		"postgres:16-alpine",
		tcpostgres.WithDatabase("eventsalsa_eventmap"),
		tcpostgres.WithUsername("postgres"),
		tcpostgres.WithPassword("postgres"),
		tcpostgres.BasicWaitStrategies(),
	)
	if err != nil {
		t.Fatalf("start postgres container: %v", err)
	}
	t.Cleanup(func() {
		termCtx, termCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer termCancel()
		if termErr := pgContainer.Terminate(termCtx); termErr != nil {
			t.Logf("terminate postgres container: %v", termErr)
		}
	})

	connStr, err := pgContainer.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatalf("get connection string: %v", err)
	}

	db, err := pgxpool.New(ctx, connStr)
	if err != nil {
		t.Fatalf("connect to postgres: %v", err)
	}
	defer db.Close()

	ddl, err := migrations.SQL(&migrations.Config{})
	if err != nil {
		t.Fatalf("migrations.SQL: %v", err)
	}
	if _, execErr := db.Exec(ctx, ddl); execErr != nil {
		t.Fatalf("bootstrap schema: %v", execErr)
	}

	eventStore := postgres.NewStore(postgres.DefaultStoreConfig())
	userID := uuid.New().String()

	// Append a v1 UserRegistered event encoded with standard persistence mapping and upcast on read.
	upcastEvents, err := persistence.ToESEvents(
		"User",
		userID,
		[]any{v1.UserRegistered{Email: "alice@example.com", Name: "Alice"}},
		persistence.WithTraceID("tr-upcast"),
		persistence.WithCausationID("cmd-upcast"),
	)
	if err != nil {
		t.Fatalf("persistence.ToESEvents: %v", err)
	}

	// Append a v2 UserRegistered event encoded with the custom email codec.
	emailCodec, err := newEmailCodec()
	if err != nil {
		t.Fatalf("newEmailCodec: %v", err)
	}
	vault := emailVault{prefix: "vault:"}
	encodedV2, err := emailCodec.Encode(
		ctx,
		vault,
		"User",
		userID,
		v2.UserRegistered{Email: "alice@example.com", Name: "Alice", Country: "BG", RegisteredAt: 1704067200},
		codec.WithTraceID("tr-custom"),
		codec.WithCausationID("cmd-custom"),
	)
	if err != nil {
		t.Fatalf("emailCodec.Encode: %v", err)
	}

	if !strings.Contains(string(encodedV2.Payload), `"vault:alice@example.com"`) {
		t.Fatalf("expected vaulted email in wire payload, got %s", encodedV2.Payload)
	}

	tx, err := db.Begin(ctx)
	if err != nil {
		t.Fatalf("begin append tx: %v", err)
	}
	if _, appendErr := eventStore.Append(ctx, tx, store.NoStream(), append(upcastEvents, encodedV2)); appendErr != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("eventStore.Append: %v", appendErr)
	}
	if commitErr := tx.Commit(ctx); commitErr != nil {
		t.Fatalf("commit append tx: %v", commitErr)
	}

	readTx, err := db.Begin(ctx)
	if err != nil {
		t.Fatalf("begin read tx: %v", err)
	}
	stream, err := eventStore.ReadStream(ctx, readTx, "User", userID, nil, nil)
	if err != nil {
		_ = readTx.Rollback(ctx)
		t.Fatalf("eventStore.ReadStream: %v", err)
	}
	if commitErr := readTx.Commit(ctx); commitErr != nil {
		t.Fatalf("commit read tx: %v", commitErr)
	}
	if stream.Len() != 2 {
		t.Fatalf("stream.Len() = %d, want 2", stream.Len())
	}

	decoder, err := newUpcastingDecoder()
	if err != nil {
		t.Fatalf("newUpcastingDecoder: %v", err)
	}
	upcasted, err := persistence.DecodeWith[v2.UserRegistered](decoder, stream.Events[0])
	if err != nil {
		t.Fatalf("DecodeWith v1 -> v2: %v", err)
	}
	if upcasted.Country != "UNKNOWN" || upcasted.Email != "alice@example.com" {
		t.Fatalf("unexpected upcasted event: %+v", upcasted)
	}

	decodedCustom, err := codec.DecodeAs[v2.UserRegistered](ctx, emailCodec, vault, stream.Events[1])
	if err != nil {
		t.Fatalf("codec.DecodeAs v2: %v", err)
	}
	if decodedCustom.Email != "alice@example.com" || decodedCustom.Country != "BG" {
		t.Fatalf("unexpected custom-decoded event: %+v", decodedCustom)
	}
}
