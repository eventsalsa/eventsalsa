module eventsalsa.dev/cqrs/examples

go 1.27.4

replace (
	eventsalsa.dev/consumer => ../../consumer
	eventsalsa.dev/cqrs => ../
	eventsalsa.dev/cqrs/persistence => ../persistence
	eventsalsa.dev/cqrs/persistence/postgres => ../persistence/postgres
	eventsalsa.dev/snapshot => ../../snapshot
	eventsalsa.dev/spectest => ../../spectest
	eventsalsa.dev/store => ../../store
)

require (
	eventsalsa.dev/cqrs v0.0.2
	eventsalsa.dev/cqrs/persistence v0.0.2
	eventsalsa.dev/cqrs/persistence/postgres v0.0.0-00010101000000-000000000000
	eventsalsa.dev/snapshot v0.0.3
	eventsalsa.dev/spectest v0.0.0-00010101000000-000000000000
	eventsalsa.dev/store v0.6.0
	github.com/ThreeDotsLabs/watermill v1.5.3
	github.com/ThreeDotsLabs/watermill-sql/v4 v4.1.5
	github.com/jackc/pgx/v5 v5.13.0
	google.golang.org/protobuf v1.36.12
)

require (
	eventsalsa.dev/consumer v0.8.0
	github.com/cenkalti/backoff/v5 v5.0.3 // indirect
	github.com/google/uuid v1.6.0 // indirect
	github.com/jackc/pgpassfile v1.0.0 // indirect
	github.com/jackc/pgservicefile v0.0.0-20240606120523-5a60cdf6a761 // indirect
	github.com/jackc/puddle/v2 v2.2.3 // indirect
	github.com/lib/pq v1.12.3 // indirect
	github.com/lithammer/shortuuid/v3 v3.0.7 // indirect
	github.com/oklog/ulid v1.3.1 // indirect
	github.com/pkg/errors v0.9.1 // indirect
	github.com/sony/gobreaker v1.0.0 // indirect
	golang.org/x/sync v0.25.0 // indirect
	golang.org/x/text v0.43.0 // indirect
)
