package postgres

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type stubAssignmentTx struct {
	pgx.Tx
	execHandlers []string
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
	return pgconn.NewCommandTag("UPDATE 1"), nil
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

func TestAssertLeaseHeld(t *testing.T) {
	leaderID := uuid.MustParse("00000000-0000-0000-0000-00000000000a")

	t.Run("active lease succeeds and locks row", func(t *testing.T) {
		tx := &stubAssignmentTx{queryRowVal: 1}
		if err := AssertLeaseHeld(context.Background(), tx, "", leaderID); err != nil {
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
