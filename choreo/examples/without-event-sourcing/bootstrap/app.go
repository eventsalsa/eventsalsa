// Package bootstrap composes the state-based invoicing persistence repository, encrypted outbox,
// inline projector, outbound gateway policies, and CQRS buses.
package bootstrap

import (
	"context"
	"net/http"
	"os"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"eventsalsa.dev/choreo/examples/without-event-sourcing/internal/invoicing/domain"
	"eventsalsa.dev/choreo/examples/without-event-sourcing/internal/invoicing/infra/gateways"
	"eventsalsa.dev/choreo/examples/without-event-sourcing/internal/invoicing/infra/persistence"
	"eventsalsa.dev/choreo/examples/without-event-sourcing/internal/invoicing/infra/policies"
	"eventsalsa.dev/cqrs/command"
	cqrspersistence "eventsalsa.dev/cqrs/persistence"
	"eventsalsa.dev/cqrs/query"
)

// DefaultDatabaseURL provides the local development PostgreSQL DSN when DATABASE_URL is unset.
//
// #nosec G101 -- local development example default DSN
const DefaultDatabaseURL = "postgres://postgres:postgres@localhost:5432/eventsalsa?sslmode=disable" //nolint:gosec // local DSN

// DatabaseURL returns DATABASE_URL from the environment or DefaultDatabaseURL when blank.
func DatabaseURL() string {
	if v := strings.TrimSpace(os.Getenv("DATABASE_URL")); v != "" {
		return v
	}
	return DefaultDatabaseURL
}

// App holds the initialized state-based invoicing buses, crypto store, policy runner, and pool.
type App struct {
	Commands *command.Bus
	Queries  *query.Bus
	Policy   *policies.BillingPolicy
	Crypto   *persistence.KeyStore
	pool     *pgxpool.Pool
}

// Close scrubs local KEK material and closes the PostgreSQL pool.
func (a *App) Close() {
	if a == nil {
		return
	}
	if a.Crypto != nil {
		a.Crypto.Close()
	}
	if a.pool != nil {
		a.pool.Close()
	}
}

// OpenPool connects to PostgreSQL and ensures the invoicing schema exists.
func OpenPool(ctx context.Context, dsn string) (*pgxpool.Pool, error) {
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return nil, err
	}
	if err := persistence.EnsureSchema(ctx, pool); err != nil {
		pool.Close()
		return nil, err
	}
	return pool, nil
}

// Open connects to PostgreSQL and composes the state-based invoicing application.
func Open(ctx context.Context, dsn, paymentGatewayURL, emailNotifierURL string) (*App, error) {
	pool, err := OpenPool(ctx, dsn)
	if err != nil {
		return nil, err
	}
	crypto, err := persistence.NewLocalCryptoStore(nil)
	if err != nil {
		pool.Close()
		return nil, err
	}
	codec, err := persistence.NewEventCodec(crypto)
	if err != nil {
		crypto.Close()
		pool.Close()
		return nil, err
	}
	outbox, err := persistence.NewSQLOutboxWriter(codec, crypto)
	if err != nil {
		crypto.Close()
		pool.Close()
		return nil, err
	}
	repo, err := persistence.NewInvoiceRepository(pool, outbox, persistence.SQLSummaryProjector{})
	if err != nil {
		crypto.Close()
		pool.Close()
		return nil, err
	}
	cmds, err := NewInvoicingCommandBus(repo.Adapter(cqrspersistence.Decider[domain.Invoice, any]{
		Initial: domain.InitialInvoice,
		Evolve:  domain.EvolveInvoice,
	}))
	if err != nil {
		crypto.Close()
		pool.Close()
		return nil, err
	}
	qs, err := NewInvoicingQueryBus(pool)
	if err != nil {
		crypto.Close()
		pool.Close()
		return nil, err
	}
	pg, err := gateways.NewHTTPPaymentGateway(paymentGatewayURL, &http.Client{})
	if err != nil {
		crypto.Close()
		pool.Close()
		return nil, err
	}
	en, err := gateways.NewHTTPEmailNotifier(emailNotifierURL, &http.Client{})
	if err != nil {
		crypto.Close()
		pool.Close()
		return nil, err
	}
	pol, err := policies.NewBillingPolicy(pg, en)
	if err != nil {
		crypto.Close()
		pool.Close()
		return nil, err
	}
	return &App{
		Commands: cmds,
		Queries:  qs,
		Policy:   pol,
		Crypto:   crypto,
		pool:     pool,
	}, nil
}
