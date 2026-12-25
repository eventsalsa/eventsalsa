package postgres

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"eventsalsa.dev/store"
)

type stubCheckpointRow struct {
	err error
}

func (r stubCheckpointRow) Scan(...any) error {
	return r.err
}

type stubCheckpointDB struct {
	execCalls   int
	lastSQL     string
	lastArgs    []any
	execErr     error
	queryRowErr error
	lastCtxDone bool
}

func (s *stubCheckpointDB) Exec(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error) {
	s.execCalls++
	s.lastSQL = sql
	s.lastArgs = arguments
	s.lastCtxDone = ctx != nil && ctx.Err() != nil
	if s.execErr != nil {
		return pgconn.NewCommandTag(""), s.execErr
	}
	return pgconn.NewCommandTag("INSERT 0 1"), nil
}

func (s *stubCheckpointDB) Query(context.Context, string, ...any) (pgx.Rows, error) {
	return nil, errors.New("unexpected Query call")
}

func (s *stubCheckpointDB) QueryRow(context.Context, string, ...any) pgx.Row {
	return stubCheckpointRow{err: s.queryRowErr}
}

type stubCheckpointTx struct {
	pgx.Tx
	queryRowErr error
}

func (s *stubCheckpointTx) QueryRow(context.Context, string, ...any) pgx.Row {
	return stubCheckpointRow{err: s.queryRowErr}
}

func TestGetCheckpointReturnsErrCheckpointNotFound(t *testing.T) {
	db := &stubCheckpointDB{queryRowErr: pgx.ErrNoRows}
	_, err := GetCheckpoint(context.Background(), db, DefaultCheckpointsTable, "missing-handler")
	if !errors.Is(err, ErrCheckpointNotFound) {
		t.Fatalf("GetCheckpoint() error = %v, want ErrCheckpointNotFound", err)
	}
	if !strings.Contains(err.Error(), "missing-handler") {
		t.Fatalf("GetCheckpoint() error = %q, want handler name", err.Error())
	}
}

func TestGetCheckpointForUpdateReturnsErrCheckpointNotFound(t *testing.T) {
	tx := &stubCheckpointTx{queryRowErr: pgx.ErrNoRows}
	_, err := GetCheckpointForUpdate(context.Background(), tx, DefaultCheckpointsTable, "missing-handler")
	if !errors.Is(err, ErrCheckpointNotFound) {
		t.Fatalf("GetCheckpointForUpdate() error = %v, want ErrCheckpointNotFound", err)
	}
	if !strings.Contains(err.Error(), "missing-handler") {
		t.Fatalf("GetCheckpointForUpdate() error = %q, want handler name", err.Error())
	}
}

func TestEnsureCheckpointExists(t *testing.T) {
	db := &stubCheckpointDB{}
	if err := EnsureCheckpointExists(context.Background(), db, "my_checkpoints", "orders"); err != nil {
		t.Fatalf("EnsureCheckpointExists() error = %v", err)
	}

	if db.execCalls != 1 {
		t.Fatalf("execCalls = %d, want 1", db.execCalls)
	}
	if !strings.Contains(db.lastSQL, "INSERT INTO my_checkpoints") ||
		!strings.Contains(db.lastSQL, "ON CONFLICT (handler_name) DO NOTHING") {
		t.Fatalf("unexpected SQL: %s", db.lastSQL)
	}
	if len(db.lastArgs) != 3 {
		t.Fatalf("len(args) = %d, want 3 (%v)", len(db.lastArgs), db.lastArgs)
	}
	if db.lastArgs[0] != "orders" || db.lastArgs[1] != "0" || db.lastArgs[2] != int64(0) {
		t.Fatalf("args = %v, want [orders 0 0]", db.lastArgs)
	}

	if err := EnsureCheckpointExists(context.Background(), nil, "my_checkpoints", "orders"); err == nil {
		t.Fatal("EnsureCheckpointExists(nil db) error = nil, want non-nil")
	}
}

func TestEnsureCheckpointExistsAt(t *testing.T) {
	t.Run("valid cursors and table resolution", func(t *testing.T) {
		tests := []struct {
			name      string
			table     string
			wantTable string
			handler   string
			cursor    store.Cursor
			wantTxArg string
			wantPos   int64
		}{
			{
				name:      "zero cursor explicit",
				table:     "custom_cp",
				wantTable: "custom_cp",
				handler:   "alpha",
				cursor:    store.Cursor{},
				wantTxArg: "0",
				wantPos:   0,
			},
			{
				name:      "positive cursor",
				table:     "custom_cp",
				wantTable: "custom_cp",
				handler:   "beta",
				cursor:    store.Cursor{TransactionID: 42, GlobalPosition: 100},
				wantTxArg: "42",
				wantPos:   100,
			},
			{
				name:      "tx boundary with zero position",
				table:     "custom_cp",
				wantTable: "custom_cp",
				handler:   "gamma",
				cursor:    store.Cursor{TransactionID: 42, GlobalPosition: 0},
				wantTxArg: "42",
				wantPos:   0,
			},
			{
				name:      "high uint64 transaction id without signed overflow",
				table:     "custom_cp",
				wantTable: "custom_cp",
				handler:   "delta",
				cursor:    store.Cursor{TransactionID: ^uint64(0), GlobalPosition: math.MaxInt64},
				wantTxArg: "18446744073709551615",
				wantPos:   math.MaxInt64,
			},
			{
				name:      "trimmed table name",
				table:     "  " + DefaultCheckpointsTable + "  ",
				wantTable: DefaultCheckpointsTable,
				handler:   "epsilon",
				cursor:    store.Cursor{TransactionID: 7, GlobalPosition: 9},
				wantTxArg: "7",
				wantPos:   9,
			},
			{
				name:      "schema-qualified table",
				table:     "infra.checkpoints_v2",
				wantTable: "infra.checkpoints_v2",
				handler:   "eta",
				cursor:    store.Cursor{TransactionID: 12, GlobalPosition: 34},
				wantTxArg: "12",
				wantPos:   34,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				db := &stubCheckpointDB{}
				err := EnsureCheckpointExistsAt(context.Background(), db, tc.table, tc.handler, tc.cursor)
				if err != nil {
					t.Fatalf("EnsureCheckpointExistsAt() error = %v", err)
				}
				if db.execCalls != 1 {
					t.Fatalf("execCalls = %d, want 1", db.execCalls)
				}
				if !strings.Contains(db.lastSQL, "INSERT INTO "+tc.wantTable+" ") {
					t.Fatalf("SQL = %q, want table %q", db.lastSQL, tc.wantTable)
				}
				if len(db.lastArgs) != 3 || db.lastArgs[0] != tc.handler || db.lastArgs[1] != tc.wantTxArg || db.lastArgs[2] != tc.wantPos {
					t.Fatalf("args = %v, want [%s %s %d]", db.lastArgs, tc.handler, tc.wantTxArg, tc.wantPos)
				}
			})
		}
	})

	t.Run("invalid inputs do not hit db", func(t *testing.T) {
		tests := []struct {
			name    string
			db      DB
			handler string
			cursor  store.Cursor
			wantSub string
		}{
			{
				name:    "nil db",
				db:      nil,
				handler: "orders",
				cursor:  store.Cursor{TransactionID: 1, GlobalPosition: 1},
				wantSub: "db is nil",
			},
			{
				name:    "empty handler name",
				db:      &stubCheckpointDB{},
				handler: "",
				cursor:  store.Cursor{TransactionID: 1, GlobalPosition: 1},
				wantSub: "handler name is empty",
			},
			{
				name:    "whitespace handler name",
				db:      &stubCheckpointDB{},
				handler: "  \n\t ",
				cursor:  store.Cursor{},
				wantSub: "handler name is empty",
			},
			{
				name:    "negative global position",
				db:      &stubCheckpointDB{},
				handler: "orders",
				cursor:  store.Cursor{TransactionID: 10, GlobalPosition: -1},
				wantSub: "non-negative",
			},
			{
				name:    "min int64 global position",
				db:      &stubCheckpointDB{},
				handler: "orders",
				cursor:  store.Cursor{TransactionID: 10, GlobalPosition: math.MinInt64},
				wantSub: "non-negative",
			},
			{
				name:    "zero tx id with positive position",
				db:      &stubCheckpointDB{},
				handler: "orders",
				cursor:  store.Cursor{TransactionID: 0, GlobalPosition: 5},
				wantSub: "requires non-zero transaction ID",
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				err := EnsureCheckpointExistsAt(context.Background(), tc.db, DefaultCheckpointsTable, tc.handler, tc.cursor)
				if err == nil || !strings.Contains(err.Error(), tc.wantSub) {
					t.Fatalf("error = %v, want substring %q", err, tc.wantSub)
				}
				if stub, ok := tc.db.(*stubCheckpointDB); ok && stub.execCalls != 0 {
					t.Fatalf("execCalls = %d, want 0 on validation error", stub.execCalls)
				}
			})
		}
	})

	t.Run("db exec error wrapped with handler name", func(t *testing.T) {
		execErr := errors.New("connection reset")
		db := &stubCheckpointDB{execErr: execErr}
		err := EnsureCheckpointExistsAt(context.Background(), db, DefaultCheckpointsTable, "orders_reactor", store.Cursor{TransactionID: 5, GlobalPosition: 8})
		if !errors.Is(err, execErr) || !strings.Contains(err.Error(), "orders_reactor") {
			t.Fatalf("error = %v, want wrapped %v mentioning orders_reactor", err, execErr)
		}
	})
}

func TestCheckpointTableAndSaveValidation(t *testing.T) {
	ctx := context.Background()
	db := &stubCheckpointDB{}
	tx := &stubCheckpointTx{}

	if _, err := GetCheckpoint(ctx, db, "", "h"); !errors.Is(err, ErrEmptyTableName) {
		t.Fatalf("GetCheckpoint(blank) = %v, want ErrEmptyTableName", err)
	}
	if _, err := GetCheckpointForUpdate(ctx, tx, " ", "h"); !errors.Is(err, ErrEmptyTableName) {
		t.Fatalf("GetCheckpointForUpdate(blank) = %v, want ErrEmptyTableName", err)
	}
	if err := EnsureCheckpointExistsAt(ctx, db, "  ", "h", store.Cursor{}); !errors.Is(err, ErrEmptyTableName) {
		t.Fatalf("EnsureCheckpointExistsAt(blank) = %v, want ErrEmptyTableName", err)
	}

	if err := SaveCheckpoint(ctx, nil, DefaultCheckpointsTable, "h", store.Cursor{}); err == nil || !strings.Contains(err.Error(), "tx is nil") {
		t.Fatalf("SaveCheckpoint(nil tx) = %v, want tx is nil", err)
	}
	if err := SaveCheckpoint(ctx, tx, DefaultCheckpointsTable, "  ", store.Cursor{}); err == nil || !strings.Contains(err.Error(), "handler name is empty") {
		t.Fatalf("SaveCheckpoint(blank handler) = %v, want handler name is empty", err)
	}
	if err := SaveCheckpoint(ctx, tx, " ", "h", store.Cursor{}); !errors.Is(err, ErrEmptyTableName) {
		t.Fatalf("SaveCheckpoint(blank table) = %v, want ErrEmptyTableName", err)
	}
	if err := SaveCheckpoint(ctx, tx, DefaultCheckpointsTable, "h", store.Cursor{TransactionID: 1, GlobalPosition: -1}); err == nil || !strings.Contains(err.Error(), "non-negative") {
		t.Fatalf("SaveCheckpoint(negative pos) = %v, want non-negative error", err)
	}
	if err := SaveCheckpoint(ctx, tx, DefaultCheckpointsTable, "h", store.Cursor{TransactionID: 0, GlobalPosition: 1}); err == nil || !strings.Contains(err.Error(), "requires non-zero transaction ID") {
		t.Fatalf("SaveCheckpoint(zero tx, pos>0) = %v, want requires non-zero transaction ID", err)
	}
}
