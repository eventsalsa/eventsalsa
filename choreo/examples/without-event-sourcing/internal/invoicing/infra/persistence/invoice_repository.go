package persistence

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"eventsalsa.dev/choreo/examples/without-event-sourcing/internal/invoicing/domain"
	cqrspersistence "eventsalsa.dev/cqrs/persistence"
	cqrspostgres "eventsalsa.dev/cqrs/persistence/postgres"
)

// OutboxWriter persists emitted domain events inside the invoice write transaction.
type OutboxWriter interface {
	Write(ctx context.Context, tx pgx.Tx, invoiceID string, emitted []any) error
}

// SummaryProjector updates the inline invoicing.invoice_summaries read model inside tx.
type SummaryProjector interface {
	Project(ctx context.Context, tx pgx.Tx, state domain.Invoice, emitted []any) error
}

// InvoiceRepository manages transactional state-based Invoice persistence without an Event Store.
type InvoiceRepository struct {
	db        cqrspostgres.TxBeginner
	outbox    OutboxWriter
	projector SummaryProjector
}

// NewInvoiceRepository constructs a state-based InvoiceRepository.
func NewInvoiceRepository(
	db cqrspostgres.TxBeginner,
	outbox OutboxWriter,
	projector SummaryProjector,
) (*InvoiceRepository, error) {
	if db == nil {
		return nil, cqrspersistence.ErrNilRepository
	}
	if outbox == nil {
		return nil, errors.New("invoicing persistence: outbox writer cannot be nil")
	}
	if projector == nil {
		return nil, errors.New("invoicing persistence: summary projector cannot be nil")
	}
	return &InvoiceRepository{
		db:        db,
		outbox:    outbox,
		projector: projector,
	}, nil
}

// Adapter returns a cqrs/persistence.Adapter that commits state updates, outbox events, and inline
// projection updates in a single PostgreSQL transaction.
func (r *InvoiceRepository) Adapter(decider cqrspersistence.Decider[domain.Invoice, any]) cqrspersistence.Adapter[domain.Invoice, any] {
	return cqrspersistence.NewAdapter(
		func(ctx context.Context, id string, decide func(domain.Invoice) ([]any, error)) error {
			return cqrspostgres.InTx(ctx, r.db, func(ctx context.Context, tx pgx.Tx) error {
				state, version, err := loadInvoiceForUpdate(ctx, tx, id)
				if errors.Is(err, cqrspersistence.ErrNotFound) {
					state = decider.Initial(id)
					version = 0
					err = nil
				}
				if err != nil {
					return err
				}

				emitted, err := decide(state)
				if err != nil {
					return err
				}
				if len(emitted) == 0 {
					return nil
				}

				nextState := state
				for _, ev := range emitted {
					nextState = decider.Evolve(nextState, ev)
				}

				if saveErr := saveInvoice(ctx, tx, version, &nextState); saveErr != nil {
					return saveErr
				}
				if outErr := r.outbox.Write(ctx, tx, nextState.ID, emitted); outErr != nil {
					return outErr
				}
				return r.projector.Project(ctx, tx, nextState, emitted)
			})
		},
	)
}

func loadInvoiceForUpdate(ctx context.Context, tx pgx.Tx, invoiceID string) (domain.Invoice, int64, error) {
	var inv domain.Invoice
	var version int64
	err := tx.QueryRow(ctx, `
		SELECT
			invoice_id,
			customer_id,
			customer_email,
			tax_id,
			status,
			total_cents,
			paid_cents,
			failure_reason,
			void_reason,
			version
		FROM invoicing.invoices
		WHERE invoice_id = $1
		FOR UPDATE
	`, invoiceID).Scan(
		&inv.ID,
		&inv.CustomerID,
		&inv.CustomerEmail,
		&inv.TaxID,
		&inv.Status,
		&inv.TotalCents,
		&inv.PaidCents,
		&inv.FailureReason,
		&inv.VoidReason,
		&version,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Invoice{}, 0, cqrspersistence.ErrNotFound
	}
	if err != nil {
		return domain.Invoice{}, 0, err
	}
	inv.Version = version
	return inv, version, nil
}

func saveInvoice(ctx context.Context, tx pgx.Tx, expectedVersion int64, inv *domain.Invoice) error {
	if expectedVersion == 0 {
		tag, err := tx.Exec(ctx, `
			INSERT INTO invoicing.invoices (
				invoice_id,
				customer_id,
				customer_email,
				tax_id,
				status,
				total_cents,
				paid_cents,
				failure_reason,
				void_reason,
				version
			) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, 1)
			ON CONFLICT (invoice_id) DO NOTHING
		`,
			inv.ID,
			inv.CustomerID,
			inv.CustomerEmail,
			inv.TaxID,
			inv.Status,
			inv.TotalCents,
			inv.PaidCents,
			inv.FailureReason,
			inv.VoidReason,
		)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return cqrspersistence.ErrConcurrencyConflict
		}
		return nil
	}

	tag, err := tx.Exec(ctx, `
		UPDATE invoicing.invoices
		SET customer_id    = $2,
			customer_email = $3,
			tax_id         = $4,
			status         = $5,
			total_cents    = $6,
			paid_cents     = $7,
			failure_reason = $8,
			void_reason    = $9,
			version        = $10 + 1
		WHERE invoice_id = $1 AND version = $10
	`,
		inv.ID,
		inv.CustomerID,
		inv.CustomerEmail,
		inv.TaxID,
		inv.Status,
		inv.TotalCents,
		inv.PaidCents,
		inv.FailureReason,
		inv.VoidReason,
		expectedVersion,
	)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return cqrspersistence.ErrConcurrencyConflict
	}
	return nil
}
