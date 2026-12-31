# State-Based PostgreSQL CQRS Reference

## `persistence.StateRepository[S]` & `FromStateRepository`

```go
type InvoiceRepo struct{ pool *pgxpool.Pool }

func (r *InvoiceRepo) Load(ctx context.Context, id string) (domain.Invoice, int64, error) {
	var inv domain.Invoice
	var ver int64
	err := r.pool.QueryRow(ctx, `
		SELECT id, status, total_cents, version FROM invoicing.invoices WHERE id = $1
	`, id).Scan(&inv.ID, &inv.Status, &inv.TotalCents, &ver)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Invoice{}, 0, persistence.ErrNotFound
	}
	return inv, ver, err
}

func (r *InvoiceRepo) Save(ctx context.Context, id string, expectedVersion int64, inv domain.Invoice) error {
	if expectedVersion == 0 {
		tag, err := r.pool.Exec(ctx, `
			INSERT INTO invoicing.invoices (id, status, total_cents, version)
			VALUES ($1, $2, $3, 1)
			ON CONFLICT (id) DO NOTHING
		`, id, inv.Status, inv.TotalCents)
		if err != nil {
			// Map secondary business-uniqueness violations (e.g., *pgconn.PgError code 23505)
			// to domain refusals rather than ErrConcurrencyConflict so retries do not mask them.
			return err
		}
		if tag.RowsAffected() == 0 {
			return persistence.ErrConcurrencyConflict
		}
		return nil
	}
	tag, err := r.pool.Exec(ctx, `
		UPDATE invoicing.invoices
		SET status = $2, total_cents = $3, version = version + 1
		WHERE id = $1 AND version = $4
	`, id, inv.Status, inv.TotalCents, expectedVersion)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return persistence.ErrConcurrencyConflict
	}
	return nil
}

adapter := persistence.FromStateRepository(repo, persistence.Decider[domain.Invoice, any]{
	Initial: domain.InitialInvoice,
	Evolve:  domain.EvolveInvoice,
})
```

## Single-Transaction Composition (`persistence.NewAdapter` + `pgx.BeginFunc`)

Use when state, inline read models, encryption keys, or SQL outbox messages must commit atomically inside one `pgx.Tx`:

```go
adapter := persistence.NewAdapter(func(ctx context.Context, id string, decide func(domain.Invoice) ([]any, error)) error {
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		state, ver, err := loadTx(ctx, tx, id)
		if errors.Is(err, persistence.ErrNotFound) {
			state, ver = decider.Initial(id), 0
		} else if err != nil {
			return err
		}
		emitted, err := decide(state)
		if err != nil || len(emitted) == 0 {
			return err
		}
		next := state
		for _, ev := range emitted {
			next = decider.Evolve(next, ev)
		}
		if err := saveTx(ctx, tx, id, ver, next); err != nil {
			return err
		}
		if err := updateInlineViewTx(ctx, tx, id, ver+1, next); err != nil {
			return err
		}
		return outboxWriter.Write(ctx, tx, id, emitted)
	})
})
```

## Explicit Read-Only Query Handler

```go
func (h *GetInvoiceHandler) Handle(ctx context.Context, q GetInvoice) (InvoiceView, error) {
	var view InvoiceView
	err := pgx.BeginTxFunc(ctx, h.pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `
			SELECT id, status, total_cents FROM invoicing.invoice_summaries_view_v1 WHERE id = $1
		`, q.ID).Scan(&view.ID, &view.Status, &view.TotalCents)
	})
	return view, err
}
```
