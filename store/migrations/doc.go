// Package migrations provides SQL migration generation.
//
// Run the migrate-gen command directly when creating a new migration file:
//
//	go run eventsalsa.dev/store/cmd/migrate-gen -output migrations
//
// For runtime or test schema bootstrapping, call migrations.SQL directly.
package migrations
