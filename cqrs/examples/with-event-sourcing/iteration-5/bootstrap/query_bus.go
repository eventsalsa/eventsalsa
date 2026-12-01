package bootstrap

import (
	"github.com/jackc/pgx/v5/pgxpool"

	orderingqueries "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/infra/queries"
	"eventsalsa.dev/cqrs/query"
)

// NewQueryBus builds the read-side query bus with observability middleware and registered handlers.
func NewQueryBus(pool *pgxpool.Pool) (*query.Bus, error) {
	qBus, err := query.NewBus(query.WithMiddleware(query.ObservabilityMiddleware()))
	if err != nil {
		return nil, err
	}
	if regErr := query.Register(qBus, &orderingqueries.GetOrderOverviewHandler{DB: pool}); regErr != nil {
		return nil, regErr
	}
	return qBus, nil
}
