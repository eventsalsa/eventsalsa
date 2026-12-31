# PostgreSQL Query Builder Reference (Squirrel)

Idiomatic `github.com/Masterminds/squirrel` + `pgx/v5` patterns for both read-side `query.Bus` handlers and write-side State-Based `persistence` repositories. Keep simple static SQL plain; use Squirrel when optional filters, conditional column updates, sorting, or pagination become dynamic.

## Builder Setup & Wildcard Escaping

```go
package queries

import (
	"context"
	"fmt"
	"strings"
	"time"

	sq "github.com/Masterminds/squirrel"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Reuse one immutable builder configured for PostgreSQL ($1, $2, ...).
var psql = sq.StatementBuilder.PlaceholderFormat(sq.Dollar)

var likeEscaper = strings.NewReplacer(
	`\`, `\\`,
	`%`, `\%`,
	`_`, `\_`,
)

func escapeLike(s string) string {
	return likeEscaper.Replace(s)
}
```

## Shared Filters & Allowlisted `ORDER BY`

```go
type ListOrdersFilter struct {
	Status            string
	ReferencePrefix   string
	CustomerEmailBidx string
	CreatedAfter      *time.Time
	CreatedBefore     *time.Time
	SortBy            string
	Limit             int
	Offset            int
}

func buildOrderFilters(f ListOrdersFilter) sq.And {
	preds := make(sq.And, 0, 5)
	if f.Status != "" {
		preds = append(preds, sq.Eq{"o.status": f.Status})
	}
	if f.ReferencePrefix != "" {
		// Escape \, %, and _ and pair with explicit ESCAPE '\'.
		preds = append(preds, sq.Expr(`o.reference ILIKE ? ESCAPE '\'`, escapeLike(f.ReferencePrefix)+"%"))
	}
	if f.CustomerEmailBidx != "" {
		// Filter encrypted fields exclusively via canonicalized HMAC blind-index columns (hex string from HMACHasher.Hash).
		preds = append(preds, sq.Eq{"o.customer_email_bidx": f.CustomerEmailBidx})
	}
	if f.CreatedAfter != nil {
		preds = append(preds, sq.GtOrEq{"o.created_at": *f.CreatedAfter})
	}
	if f.CreatedBefore != nil {
		preds = append(preds, sq.LtOrEq{"o.created_at": *f.CreatedBefore})
	}
	return preds
}

func orderSortClause(sortBy string) ([]string, error) {
	// Map caller sort keys through an explicit allowlist and append a unique tie-breaker.
	switch sortBy {
	case "", "created_desc":
		return []string{"o.created_at DESC", "o.id DESC"}, nil
	case "created_asc":
		return []string{"o.created_at ASC", "o.id ASC"}, nil
	case "total_desc":
		return []string{"o.total_cents DESC", "o.id DESC"}, nil
	default:
		return nil, fmt.Errorf("unsupported sort key %q", sortBy)
	}
}
```

## Read-Only Offset Pagination & Matching `COUNT(*)`

```go
const maxPageSize = 100

func validatePage(limit, offset int) (uint64, uint64, error) {
	if limit <= 0 || limit > maxPageSize {
		return 0, 0, fmt.Errorf("limit must be between 1 and %d", maxPageSize)
	}
	if offset < 0 {
		return 0, 0, fmt.Errorf("offset must be non-negative")
	}
	return uint64(limit), uint64(offset), nil
}

type OrderRow struct {
	ID         string
	Reference  string
	Status     string
	TotalCents int64
	CreatedAt  time.Time
}

func listOrders(ctx context.Context, pool *pgxpool.Pool, f ListOrdersFilter) ([]OrderRow, int64, error) {
	limit, offset, err := validatePage(f.Limit, f.Offset)
	if err != nil {
		return nil, 0, err
	}
	sortCols, err := orderSortClause(f.SortBy)
	if err != nil {
		return nil, 0, err
	}

	preds := buildOrderFilters(f)
	listSQL, listArgs, err := psql.
		Select("o.id", "o.reference", "o.status", "o.total_cents", "o.created_at").
		From("ordering.order_summaries_view_v1 o").
		Where(preds).
		OrderBy(sortCols...).
		Limit(limit).
		Offset(offset).
		ToSql()
	if err != nil {
		return nil, 0, fmt.Errorf("build list orders SQL: %w", err)
	}

	countSQL, countArgs, err := psql.
		Select("COUNT(*)").
		From("ordering.order_summaries_view_v1 o").
		Where(preds).
		ToSql()
	if err != nil {
		return nil, 0, fmt.Errorf("build count orders SQL: %w", err)
	}

	var rowsOut []OrderRow
	var total int64
	// Use RepeatableRead so COUNT(*) and list observe one consistent snapshot under concurrent writes.
	err = pgx.BeginTxFunc(ctx, pool, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
		if cErr := tx.QueryRow(ctx, countSQL, countArgs...).Scan(&total); cErr != nil {
			return cErr
		}
		rows, qErr := tx.Query(ctx, listSQL, listArgs...)
		if qErr != nil {
			return qErr
		}
		defer rows.Close()
		for rows.Next() {
			var row OrderRow
			if sErr := rows.Scan(&row.ID, &row.Reference, &row.Status, &row.TotalCents, &row.CreatedAt); sErr != nil {
				return sErr
			}
			rowsOut = append(rowsOut, row)
		}
		return rows.Err()
	})
	return rowsOut, total, err
}
```

## Keyset Pagination (Preferred on Large Tables)

Fetch `limit + 1` rows ordered deterministically by `(created_at DESC, id DESC)` to detect `hasMore` without a separate `COUNT(*)` (keep cursor predicates aligned with the fixed sort columns/direction and `NOT NULL` columns):

```go
type OrderCursor struct {
	CreatedAt time.Time
	ID        string
}

func buildKeysetQuery(f ListOrdersFilter, cur *OrderCursor, limit int) (string, []any, error) {
	if limit <= 0 || limit > maxPageSize {
		return "", nil, fmt.Errorf("limit must be between 1 and %d", maxPageSize)
	}
	preds := buildOrderFilters(f)
	if cur != nil {
		preds = append(preds, sq.Expr("(o.created_at, o.id) < (?, ?)", cur.CreatedAt, cur.ID))
	}
	return psql.
		Select("o.id", "o.reference", "o.status", "o.total_cents", "o.created_at").
		From("ordering.order_summaries_view_v1 o").
		Where(preds).
		OrderBy("o.created_at DESC", "o.id DESC").
		Limit(uint64(limit) + 1).
		ToSql()
}
```

## Write-Side Conditional State-Based Update (OCC)

Inside `<ctx>/infra/persistence`, build dynamic updates for changed fields only, skip empty patches so `version` is not bumped spuriously, and always enforce optimistic concurrency (`WHERE id = $1 AND version = $N`):

```go
type InvoicePatch struct {
	Status     *string
	TotalCents *int64
	ClearNotes bool
}

func buildInvoiceUpdate(id string, expectedVersion int64, now time.Time, p InvoicePatch) (sqlStr string, args []any, changed bool, err error) {
	ub := psql.Update("invoicing.invoices")
	if p.Status != nil {
		ub = ub.Set("status", *p.Status)
		changed = true
	}
	if p.TotalCents != nil {
		ub = ub.Set("total_cents", *p.TotalCents)
		changed = true
	}
	if p.ClearNotes {
		ub = ub.Set("notes", nil)
		changed = true
	}
	if !changed {
		return "", nil, false, nil
	}
	sqlStr, args, err = ub.
		Set("version", sq.Expr("version + 1")).
		Set("updated_at", now).
		Where(sq.Eq{"id": id, "version": expectedVersion}).
		ToSql()
	return sqlStr, args, true, err
}

func updateInvoiceTx(ctx context.Context, tx pgx.Tx, id string, expectedVersion int64, now time.Time, p InvoicePatch) error {
	sqlStr, args, changed, err := buildInvoiceUpdate(id, expectedVersion, now, p)
	if err != nil {
		return fmt.Errorf("build update invoice SQL: %w", err)
	}
	if !changed {
		return nil
	}
	tag, err := tx.Exec(ctx, sqlStr, args...)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		// In <ctx>/infra/persistence, return persistence.ErrConcurrencyConflict.
		return fmt.Errorf("invoice %s version %d: concurrency conflict", id, expectedVersion)
	}
	return nil
}
```

Multi-row aggregate child inserts inside the same transaction follow the same pattern using `psql.Insert("invoicing.invoice_lines").Columns(...).Values(...)` (checking `ToSql()` errors and executing on the same explicit `pgx.Tx`).
