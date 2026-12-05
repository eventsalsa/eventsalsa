package persistence_test

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"

	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/payments/infra/persistence"
	"eventsalsa.dev/cqrs/persistence/postgres"
	"eventsalsa.dev/store"
)

type stubTxBeginner struct{}

func (stubTxBeginner) BeginTx(context.Context, pgx.TxOptions) (pgx.Tx, error) { //nolint:gocritic // matches postgres.TxBeginner
	return nil, errors.New("unused")
}

type stubEventStore struct{}

func (stubEventStore) ReadStream(context.Context, pgx.Tx, string, string, *int64, *int64) (store.Stream, error) {
	return store.Stream{}, nil
}

func (stubEventStore) Append(context.Context, pgx.Tx, store.ExpectedVersion, []store.Event) (store.AppendResult, error) {
	return store.AppendResult{}, nil
}

func TestNewPaymentAdapterValidation(t *testing.T) {
	t.Parallel()

	if _, err := persistence.NewPaymentAdapter(nil, stubEventStore{}); !errors.Is(err, postgres.ErrNilDB) {
		t.Fatalf("missing DB err = %v, want %v", err, postgres.ErrNilDB)
	}
	if _, err := persistence.NewPaymentAdapter(stubTxBeginner{}, nil); !errors.Is(err, postgres.ErrNilEventStore) {
		t.Fatalf("missing EventStore err = %v, want %v", err, postgres.ErrNilEventStore)
	}
}
