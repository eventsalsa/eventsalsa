// Package snapshot provides stream state snapshotting for event-sourced systems.
//
// This package enables periodic state persistence of stream states to optimize load times.
// By loading the latest snapshot and replaying only subsequent events instead of replaying
// the entire stream from version 1, read performance remains fast even for streams with
// long histories.
//
// Key features:
//
//   - Low-level persistence: Store interface for raw byte snapshot Get, Put, and Delete operations.
//   - High-level orchestration: Repository[T] generic wrapper to automate rehydration via ApplyBatch.
//   - Schema evolution & upcasting: Automatic version-checking with sequential in-memory Upcasters to eliminate full replay spikes.
//   - Resilient cache semantics: Snapshots are disposable; non-fatal corrupt or missing snapshots transparently fall back to event replay, while store/stream read errors, context errors, pgx/pgconn transaction and connection errors, network errors, and IsFatalError matches fail fast to avoid transaction poisoning and masked outages.
//   - Strict mode sentinel: FailOnCorruptSnapshot wraps non-fatal snapshot failures with ErrCorruptSnapshot.
//   - Pluggable transactional serialization and transport: Codec[T] and PayloadTransformer both receive ctx, pgx.Tx, and PayloadMeta (with PureCodec and PureTransformer helpers for side-effect-free adapters).
//   - Fast save path: SkipStreamVerification skips redundant event-log existence queries when Save runs right after Append.
//
// The postgres package provides the PostgreSQL implementation of the Store interface.
//
// Example usage:
//
//	res, err := repo.Load(ctx, tx, userID)
//	if err != nil {
//		return err
//	}
//	// ... run domain logic and append events ...
//	appendRes, err := eventStore.Append(ctx, tx, store.Exact(res.StreamVersion), events)
//	if err != nil {
//		return err
//	}
//	policy, err := snapshot.EveryNEvents(100)
//	if err != nil {
//		return err
//	}
//	shouldSnap, err := res.ShouldSnapshot(policy, int64(len(events)))
//	if err != nil {
//		return err
//	}
//	if shouldSnap {
//		err = repo.Save(ctx, tx, userID, appendRes.ToVersion(), updatedUser)
//		if err != nil {
//			return err
//		}
//	}
package snapshot
