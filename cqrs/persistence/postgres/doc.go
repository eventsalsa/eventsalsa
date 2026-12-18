// Package postgres provides PostgreSQL-native transaction scoping, EventRepository wiring
// over eventsalsa.dev/store, inline projection hooks, explicit-DBTX batch event mapping, and
// causal event bridging for eventsalsa.dev/cqrs/persistence.
//
// Explicit transaction ownership (no context-carried transactions):
//   - Narrow by default: EventRepository (NewEventRepository) and NewSnapshotAdapter manage
//     short pgx.ReadOnly transactions on reads (Load) and short read-write transactions on writes
//     (Append, inline projections, and optional snapshot Save), releasing read connections before
//     domain decision logic runs.
//   - Explicit composition: open explicit transactions with InTx / InReadTx and compose
//     LoadTx / AppendTx (with caller-managed pgx.Tx), or set SnapshotAdapterConfig.SingleTx when
//     Load -> Decide -> Append -> Save must share a single write transaction.
//   - Explicit DBTX codecs: EventCodec[E] operates over event batches and receives an explicit
//     DBTX executor (tx inside InTx/InReadTx) for auxiliary database queries such as keystore
//     lookups during Encode (inside InTx) and Decode.
package postgres
