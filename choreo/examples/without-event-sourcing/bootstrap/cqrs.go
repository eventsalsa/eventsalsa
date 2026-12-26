package bootstrap

import (
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"eventsalsa.dev/choreo/examples/without-event-sourcing/internal/invoicing/domain"
	invoicingcqrs "eventsalsa.dev/choreo/examples/without-event-sourcing/internal/invoicing/infra/cqrs"
	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/persistence"
	cqrspostgres "eventsalsa.dev/cqrs/persistence/postgres"
	"eventsalsa.dev/cqrs/query"
)

// NewInvoicingCommandBus registers invoicing handlers with standard middleware ordering and optional inner middleware.
func NewInvoicingCommandBus(
	invoices persistence.Adapter[domain.Invoice, any],
	innerMiddleware ...command.Middleware,
) (*command.Bus, error) {
	obsMW, err := command.ObservabilityMiddleware()
	if err != nil {
		return nil, err
	}
	classifyMW, err := command.ErrorClassifierMiddleware(invoicingcqrs.ClassifyError)
	if err != nil {
		return nil, err
	}
	retryMW, err := command.RetryMiddleware(command.RetryConfig{
		MaxAttempts: 3,
		BaseBackoff: 5 * time.Millisecond,
		MaxBackoff:  25 * time.Millisecond,
		RetryIf:     cqrspostgres.IsConcurrencyConflict,
	})
	if err != nil {
		return nil, err
	}
	middlewares := []command.Middleware{
		obsMW,
		command.DisallowNestedCommandMiddleware(),
	}
	for _, mw := range innerMiddleware {
		if mw != nil {
			middlewares = append(middlewares, mw)
		}
	}
	middlewares = append(middlewares, classifyMW, retryMW)

	bus, err := command.NewBus(
		command.WithMiddleware(middlewares...),
	)
	if err != nil {
		return nil, err
	}

	issueH, err := persistence.NewCommandHandler(
		invoices,
		func(cmd domain.IssueInvoice) string { return cmd.InvoiceID },
		domain.DecideIssueInvoice,
	)
	if err != nil {
		return nil, err
	}
	if regErr := command.Register(bus, invoicingcqrs.NewIssueInvoiceHandler(issueH)); regErr != nil {
		return nil, regErr
	}

	sendH, err := persistence.NewCommandHandler(
		invoices,
		func(cmd domain.SendInvoice) string { return cmd.InvoiceID },
		domain.DecideSendInvoice,
	)
	if err != nil {
		return nil, err
	}
	if regErr := command.Register(bus, invoicingcqrs.NewSendInvoiceHandler(sendH)); regErr != nil {
		return nil, regErr
	}

	settleH, err := persistence.NewCommandHandler(
		invoices,
		func(cmd domain.RecordSettlement) string { return cmd.InvoiceID },
		domain.DecideRecordSettlement,
	)
	if err != nil {
		return nil, err
	}
	if regErr := command.Register(bus, invoicingcqrs.NewRecordSettlementHandler(settleH)); regErr != nil {
		return nil, regErr
	}

	voidH, err := persistence.NewCommandHandler(
		invoices,
		func(cmd domain.VoidInvoice) string { return cmd.InvoiceID },
		domain.DecideVoidInvoice,
	)
	if err != nil {
		return nil, err
	}
	if err := command.Register(bus, invoicingcqrs.NewVoidInvoiceHandler(voidH)); err != nil {
		return nil, err
	}

	return bus, nil
}

// NewInvoicingQueryBus constructs the invoicing query bus backed by pool.
func NewInvoicingQueryBus(pool *pgxpool.Pool) (*query.Bus, error) {
	obsMW, err := query.ObservabilityMiddleware()
	if err != nil {
		return nil, err
	}
	bus, err := query.NewBus(query.WithMiddleware(obsMW, query.DisallowInCommandMiddleware()))
	if err != nil {
		return nil, err
	}
	if err := query.Register(bus, &invoicingcqrs.GetInvoiceSummaryHandler{DB: pool}); err != nil {
		return nil, err
	}
	return bus, nil
}
