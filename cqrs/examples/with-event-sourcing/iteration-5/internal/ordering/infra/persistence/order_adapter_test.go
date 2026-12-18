package persistence_test

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"

	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/infra/persistence"
	"eventsalsa.dev/cqrs/persistence/postgres"
	"eventsalsa.dev/snapshot"
	"eventsalsa.dev/store"
)

type stubTxBeginner struct{}

func (stubTxBeginner) BeginTx(context.Context, pgx.TxOptions) (pgx.Tx, error) { //nolint:gocritic // matches postgres.TxBeginner
	return nil, errors.New("unused")
}

type stubStoreAndReader struct{}

func (stubStoreAndReader) ReadStream(
	context.Context,
	pgx.Tx,
	string, string,
	*int64, *int64,
) (store.Stream, error) {
	return store.Stream{}, nil
}

func (stubStoreAndReader) Append(
	context.Context,
	pgx.Tx,
	store.ExpectedVersion,
	[]store.Event,
) (store.AppendResult, error) {
	return store.AppendResult{}, nil
}

type stubSnapshotStore struct{}

func (stubSnapshotStore) Get(context.Context, pgx.Tx, string, string, int) (snapshot.Snapshot, error) {
	return snapshot.Snapshot{}, nil
}

func (stubSnapshotStore) Put(context.Context, pgx.Tx, *snapshot.Snapshot) error {
	return nil
}

func (stubSnapshotStore) Delete(context.Context, pgx.Tx, string, string) error {
	return nil
}

func TestNewOrderAdapterValidation(t *testing.T) {
	t.Parallel()

	if _, err := persistence.NewOrderAdapter(nil, stubStoreAndReader{}, stubSnapshotStore{}); !errors.Is(
		err, postgres.ErrNilDB,
	) {
		t.Fatalf("missing DB err = %v, want %v", err, postgres.ErrNilDB)
	}
	if _, err := persistence.NewOrderAdapter(stubTxBeginner{}, nil, stubSnapshotStore{}); !errors.Is(
		err, postgres.ErrNilEventStore,
	) {
		t.Fatalf("missing EventStore err = %v, want %v", err, postgres.ErrNilEventStore)
	}
	if _, err := persistence.NewOrderAdapter(stubTxBeginner{}, stubStoreAndReader{}, nil); !errors.Is(
		err, postgres.ErrNilSnapshotStore,
	) {
		t.Fatalf("missing SnapshotStore err = %v, want %v", err, postgres.ErrNilSnapshotStore)
	}
	if _, err := persistence.NewOrderAdapter(
		stubTxBeginner{},
		stubStoreAndReader{},
		stubSnapshotStore{},
		postgres.ProjectionFunc(func(context.Context, pgx.Tx, store.PersistedEvent) error { return nil }),
	); err != nil {
		t.Fatalf("NewOrderAdapter with inline projection failed: %v", err)
	}
}
