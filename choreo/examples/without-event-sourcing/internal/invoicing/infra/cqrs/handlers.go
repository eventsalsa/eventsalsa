package cqrs

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"eventsalsa.dev/choreo/examples/without-event-sourcing/internal/invoicing/domain"
	"eventsalsa.dev/choreo/examples/without-event-sourcing/internal/invoicing/public"
	"eventsalsa.dev/choreo/examples/without-event-sourcing/internal/invoicing/public/commands"
	"eventsalsa.dev/choreo/examples/without-event-sourcing/internal/invoicing/public/queries"
	"eventsalsa.dev/cqrs/command"
)

// NewIssueInvoiceHandler adapts commands.IssueInvoice to domain.IssueInvoice.
func NewIssueInvoiceHandler(next command.Handler[domain.IssueInvoice]) command.Handler[commands.IssueInvoice] {
	return command.Func[commands.IssueInvoice](func(ctx context.Context, cmd commands.IssueInvoice) error {
		if strings.TrimSpace(cmd.InvoiceID) == "" {
			return public.ErrInvalidCommand
		}
		return next.Handle(ctx, domain.IssueInvoice{
			InvoiceID:     cmd.InvoiceID,
			CustomerID:    cmd.CustomerID,
			CustomerEmail: cmd.CustomerEmail,
			TaxID:         cmd.TaxID,
			TotalCents:    cmd.TotalCents,
		})
	})
}

// NewSendInvoiceHandler adapts commands.SendInvoice to domain.SendInvoice.
func NewSendInvoiceHandler(next command.Handler[domain.SendInvoice]) command.Handler[commands.SendInvoice] {
	return command.Func[commands.SendInvoice](func(ctx context.Context, cmd commands.SendInvoice) error {
		if strings.TrimSpace(cmd.InvoiceID) == "" {
			return public.ErrInvalidCommand
		}
		return next.Handle(ctx, domain.SendInvoice{InvoiceID: cmd.InvoiceID})
	})
}

// NewRecordSettlementHandler adapts commands.RecordSettlement to domain.RecordSettlement.
func NewRecordSettlementHandler(next command.Handler[domain.RecordSettlement]) command.Handler[commands.RecordSettlement] {
	return command.Func[commands.RecordSettlement](func(ctx context.Context, cmd commands.RecordSettlement) error {
		if strings.TrimSpace(cmd.InvoiceID) == "" {
			return public.ErrInvalidCommand
		}
		return next.Handle(ctx, domain.RecordSettlement{
			InvoiceID:   cmd.InvoiceID,
			Status:      cmd.Status,
			AmountCents: cmd.AmountCents,
			Reason:      cmd.Reason,
		})
	})
}

// NewVoidInvoiceHandler adapts commands.VoidInvoice to domain.VoidInvoice.
func NewVoidInvoiceHandler(next command.Handler[domain.VoidInvoice]) command.Handler[commands.VoidInvoice] {
	return command.Func[commands.VoidInvoice](func(ctx context.Context, cmd commands.VoidInvoice) error {
		if strings.TrimSpace(cmd.InvoiceID) == "" {
			return public.ErrInvalidCommand
		}
		return next.Handle(ctx, domain.VoidInvoice{
			InvoiceID: cmd.InvoiceID,
			Reason:    cmd.Reason,
		})
	})
}

// GetInvoiceSummaryHandler queries the inline invoicing.invoice_summaries read model.
type GetInvoiceSummaryHandler struct {
	DB *pgxpool.Pool
}

// Handle fetches the InvoiceSummary for q.InvoiceID.
func (h *GetInvoiceSummaryHandler) Handle(ctx context.Context, q queries.GetInvoiceSummaryV1) (*queries.InvoiceSummary, error) {
	if h == nil || h.DB == nil {
		return nil, errors.New("invoicing query: database pool is not configured")
	}
	var s queries.InvoiceSummary
	err := h.DB.QueryRow(ctx, `
		SELECT
			invoice_id,
			customer_id,
			status,
			total_cents,
			paid_cents,
			failure_reason,
			void_reason,
			version
		FROM invoicing.invoice_summaries
		WHERE invoice_id = $1
	`, q.InvoiceID).Scan(
		&s.InvoiceID,
		&s.CustomerID,
		&s.Status,
		&s.TotalCents,
		&s.PaidCents,
		&s.FailureReason,
		&s.VoidReason,
		&s.Version,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, public.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	s.DisplayTotal = fmt.Sprintf("$%.2f", float64(s.TotalCents)/100.0)
	return &s, nil
}
