module eventsalsa.dev/consumer/examples

go 1.27.4

replace (
	eventsalsa.dev/consumer => ../
	eventsalsa.dev/store => ../../store
)

require (
	eventsalsa.dev/consumer v0.10.1
	eventsalsa.dev/store v0.9.0
	github.com/jackc/pgx/v5 v5.13.0
)

require (
	github.com/jackc/pgpassfile v1.0.0 // indirect
	github.com/jackc/pgservicefile v0.0.0-20240606120523-5a60cdf6a761 // indirect
	github.com/jackc/puddle/v2 v2.2.3 // indirect
	github.com/lib/pq v1.12.3 // indirect
	golang.org/x/sync v0.25.0 // indirect
	golang.org/x/text v0.43.0 // indirect
)
