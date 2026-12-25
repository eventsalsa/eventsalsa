package postgres

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type stubAssignmentTx struct {
	pgx.Tx
	execHandlers []string
	execTag      pgconn.CommandTag
	queryRowSQL  string
	queryRowArgs []any
	queryRowErr  error
	queryRowVal  int
}

func (t *stubAssignmentTx) Exec(_ context.Context, _ string, arguments ...any) (pgconn.CommandTag, error) {
	if len(arguments) == 2 {
		if handlerName, ok := arguments[1].(string); ok {
			t.execHandlers = append(t.execHandlers, handlerName)
		}
	}
	if t.execTag.String() != "" {
		return t.execTag, nil
	}
	return pgconn.NewCommandTag("UPDATE 1"), nil
}

type stubLeaseDB struct {
	DB
	tag pgconn.CommandTag
	err error
}

func (d *stubLeaseDB) Exec(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
	return d.tag, d.err
}

func (t *stubAssignmentTx) QueryRow(_ context.Context, sql string, args ...any) pgx.Row {
	t.queryRowSQL = sql
	t.queryRowArgs = args
	return stubIntRow{val: t.queryRowVal, err: t.queryRowErr}
}

type stubIntRow struct {
	val int
	err error
}

func (r stubIntRow) Scan(dest ...any) error {
	if r.err != nil {
		return r.err
	}
	if len(dest) == 1 {
		if p, ok := dest[0].(*int); ok {
			*p = r.val
		}
	}
	return nil
}

func TestSetAssignments_UpdatesInSortedHandlerOrder(t *testing.T) {
	instanceA := uuid.MustParse("00000000-0000-0000-0000-000000000001")
	instanceB := uuid.MustParse("00000000-0000-0000-0000-000000000002")

	assignments := map[string]uuid.UUID{
		"zeta":    instanceA,
		"alpha":   instanceB,
		"delta":   instanceA,
		"beta":    instanceB,
		"epsilon": instanceA,
		"gamma":   instanceB,
	}
	want := []string{"alpha", "beta", "delta", "epsilon", "gamma", "zeta"}

	for range 20 {
		tx := &stubAssignmentTx{}
		if err := SetAssignments(context.Background(), tx, DefaultAssignmentsTable, assignments); err != nil {
			t.Fatalf("SetAssignments() error = %v", err)
		}
		if !slices.Equal(tx.execHandlers, want) {
			t.Fatalf("update order = %v, want %v", tx.execHandlers, want)
		}
	}
}

func TestSetAssignments_MissingHandlerReturnsNotFound(t *testing.T) {
	tx := &stubAssignmentTx{execTag: pgconn.NewCommandTag("UPDATE 0")}
	err := SetAssignments(context.Background(), tx, DefaultAssignmentsTable, map[string]uuid.UUID{
		"missing": uuid.MustParse("00000000-0000-0000-0000-000000000001"),
	})
	if !errors.Is(err, ErrHandlerAssignmentNotFound) {
		t.Fatalf("SetAssignments() error = %v, want ErrHandlerAssignmentNotFound", err)
	}
}

func TestReleaseLease_ChecksRowsAffected(t *testing.T) {
	id := uuid.MustParse("00000000-0000-0000-0000-00000000000a")

	t.Run("returns ErrLeaseNotHeld when no row updated", func(t *testing.T) {
		db := &stubLeaseDB{tag: pgconn.NewCommandTag("UPDATE 0")}
		if err := ReleaseLease(context.Background(), db, DefaultLeaderLeasesTable, id); !errors.Is(err, ErrLeaseNotHeld) {
			t.Fatalf("ReleaseLease() error = %v, want ErrLeaseNotHeld", err)
		}
	})

	t.Run("succeeds when lease row updated", func(t *testing.T) {
		db := &stubLeaseDB{tag: pgconn.NewCommandTag("UPDATE 1")}
		if err := ReleaseLease(context.Background(), db, DefaultLeaderLeasesTable, id); err != nil {
			t.Fatalf("ReleaseLease() error = %v, want nil", err)
		}
	})
}

func TestAssertLeaseHeld(t *testing.T) {
	leaderID := uuid.MustParse("00000000-0000-0000-0000-00000000000a")

	t.Run("active lease succeeds and locks row", func(t *testing.T) {
		tx := &stubAssignmentTx{queryRowVal: 1}
		if err := AssertLeaseHeld(context.Background(), tx, DefaultLeaderLeasesTable, leaderID); err != nil {
			t.Fatalf("AssertLeaseHeld() error = %v", err)
		}
		if !strings.Contains(tx.queryRowSQL, DefaultLeaderLeasesTable) {
			t.Fatalf("SQL = %q, want default table %q", tx.queryRowSQL, DefaultLeaderLeasesTable)
		}
		for _, want := range []string{"lease_key = 'leader'", "leader_id = $1", "expires_at >= clock_timestamp()", "FOR UPDATE"} {
			if !strings.Contains(tx.queryRowSQL, want) {
				t.Fatalf("SQL = %q, missing %q", tx.queryRowSQL, want)
			}
		}
		if len(tx.queryRowArgs) != 1 {
			t.Fatalf("len(args) = %d, want 1", len(tx.queryRowArgs))
		}
	})

	t.Run("empty table returns ErrEmptyTableName", func(t *testing.T) {
		tx := &stubAssignmentTx{queryRowVal: 1}
		if err := AssertLeaseHeld(context.Background(), tx, "  ", leaderID); !errors.Is(err, ErrEmptyTableName) {
			t.Fatalf("AssertLeaseHeld(blank) error = %v, want ErrEmptyTableName", err)
		}
	})

	t.Run("no matching row returns ErrLeaseNotHeld", func(t *testing.T) {
		tx := &stubAssignmentTx{queryRowErr: pgx.ErrNoRows}
		err := AssertLeaseHeld(context.Background(), tx, "custom.leader_leases", leaderID)
		if !errors.Is(err, ErrLeaseNotHeld) {
			t.Fatalf("AssertLeaseHeld() error = %v, want ErrLeaseNotHeld", err)
		}
		if !strings.Contains(tx.queryRowSQL, "custom.leader_leases") {
			t.Fatalf("SQL = %q, want table custom.leader_leases", tx.queryRowSQL)
		}
	})

	t.Run("query error is wrapped", func(t *testing.T) {
		boom := errors.New("connection lost")
		tx := &stubAssignmentTx{queryRowErr: boom}
		err := AssertLeaseHeld(context.Background(), tx, DefaultLeaderLeasesTable, leaderID)
		if !errors.Is(err, boom) {
			t.Fatalf("AssertLeaseHeld() error = %v, want wrapped %v", err, boom)
		}
		if errors.Is(err, ErrLeaseNotHeld) {
			t.Fatalf("AssertLeaseHeld() error = %v, must not match ErrLeaseNotHeld", err)
		}
	})
}

func TestPostgresTableNameValidation(t *testing.T) {
	ctx := context.Background()
	id := uuid.New()
	tx := &stubAssignmentTx{}

	if err := EnsureHandlersRegistered(ctx, nil, " ", nil); !errors.Is(err, ErrEmptyTableName) {
		t.Fatalf("EnsureHandlersRegistered(blank, empty) = %v, want ErrEmptyTableName", err)
	}
	if err := SetAssignments(ctx, tx, "", nil); !errors.Is(err, ErrEmptyTableName) {
		t.Fatalf("SetAssignments(blank, empty) = %v, want ErrEmptyTableName", err)
	}
	if _, err := GetAssignments(ctx, nil, "  "); !errors.Is(err, ErrEmptyTableName) {
		t.Fatalf("GetAssignments(blank) = %v, want ErrEmptyTableName", err)
	}
	if err := RegisterInstance(ctx, nil, "", id); !errors.Is(err, ErrEmptyTableName) {
		t.Fatalf("RegisterInstance(blank) = %v, want ErrEmptyTableName", err)
	}
	if _, err := CleanupStaleInstances(ctx, nil, "", time.Second); !errors.Is(err, ErrEmptyTableName) {
		t.Fatalf("CleanupStaleInstances(blank) = %v, want ErrEmptyTableName", err)
	}
	if err := UpdateHeartbeat(ctx, nil, "", id); !errors.Is(err, ErrEmptyTableName) {
		t.Fatalf("UpdateHeartbeat(blank) = %v, want ErrEmptyTableName", err)
	}
	if _, err := ListLiveInstances(ctx, nil, "", time.Second); !errors.Is(err, ErrEmptyTableName) {
		t.Fatalf("ListLiveInstances(blank) = %v, want ErrEmptyTableName", err)
	}
	if err := RemoveInstance(ctx, nil, "", id); !errors.Is(err, ErrEmptyTableName) {
		t.Fatalf("RemoveInstance(blank) = %v, want ErrEmptyTableName", err)
	}
	if _, err := TryAcquireLease(ctx, nil, "", id, time.Second); !errors.Is(err, ErrEmptyTableName) {
		t.Fatalf("TryAcquireLease(blank) = %v, want ErrEmptyTableName", err)
	}
	if err := ReleaseLease(ctx, nil, "", id); !errors.Is(err, ErrEmptyTableName) {
		t.Fatalf("ReleaseLease(blank) = %v, want ErrEmptyTableName", err)
	}
	if _, _, err := GetLease(ctx, nil, ""); !errors.Is(err, ErrEmptyTableName) {
		t.Fatalf("GetLease(blank) = %v, want ErrEmptyTableName", err)
	}
}

func TestPostgresDurationValidation(t *testing.T) {
	ctx := context.Background()
	id := uuid.New()

	for _, d := range []time.Duration{-time.Second, 0, time.Nanosecond, 999 * time.Nanosecond} {
		if _, err := TryAcquireLease(ctx, nil, DefaultLeaderLeasesTable, id, d); err == nil {
			t.Fatalf("TryAcquireLease(%s) = nil, want error", d)
		}
		if _, err := ListLiveInstances(ctx, nil, DefaultInstancesTable, d); err == nil {
			t.Fatalf("ListLiveInstances(%s) = nil, want error", d)
		}
		if _, err := CleanupStaleInstances(ctx, nil, DefaultInstancesTable, d); err == nil {
			t.Fatalf("CleanupStaleInstances(%s) = nil, want error", d)
		}
	}
}
