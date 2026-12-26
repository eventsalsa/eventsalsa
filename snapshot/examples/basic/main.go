package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"eventsalsa.dev/store"
	storemigrations "eventsalsa.dev/store/migrations"
	storepostgres "eventsalsa.dev/store/postgres"

	"eventsalsa.dev/snapshot"
	snapshotmigrations "eventsalsa.dev/snapshot/migrations"
	snapshotpostgres "eventsalsa.dev/snapshot/postgres"
)

const (
	streamTypeUser       = "User"
	defaultEventVersion  = 1
	maxDecompressedBytes = 1 << 20 // 1 MiB safety cap for GzipWithMaxBytes
	// #nosec G101 -- local development example default DSN
	defaultDatabaseURL = "host=localhost port=5432 user=postgres password=postgres dbname=eventsalsa_example sslmode=disable" //nolint:gosec,lll // G101: local development example default DSN
)

var errExampleKeyUnavailable = errors.New("example encryption key unavailable")

// User is a clean domain model with no eventsalsa dependencies or embedded types.
type User struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Email   string `json:"email"`
	Tier    string `json:"tier,omitempty"` // Introduced in schema version 2.
	Version int64  `json:"version"`
}

// UserCreated event payload (event version 1).
type UserCreated struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

// UserEmailChanged event payload (event version 1).
type UserEmailChanged struct {
	Email string `json:"email"`
}

// UserNameChanged event payload (event version 1).
type UserNameChanged struct {
	Name string `json:"name"`
}

type exampleDeps struct {
	db            *pgxpool.Pool
	eventStore    *storepostgres.Store
	snapshotStore *snapshotpostgres.Store
	hmacKey       []byte
}

func main() {
	if err := runMain(); err != nil {
		log.Print(err)
		os.Exit(1)
	}
}

func runMain() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	return run(ctx)
}

func databaseURL() string {
	if dsn := strings.TrimSpace(os.Getenv("DATABASE_URL")); dsn != "" {
		return dsn
	}
	return defaultDatabaseURL
}

func run(ctx context.Context) error {
	db, err := pgxpool.New(ctx, databaseURL())
	if err != nil {
		return fmt.Errorf("connect to database (set DATABASE_URL or ensure PostgreSQL is running): %w", err)
	}
	defer db.Close()

	if err := db.Ping(ctx); err != nil {
		return fmt.Errorf("ping database (set DATABASE_URL or ensure PostgreSQL is running): %w", err)
	}

	return runWithPool(ctx, db)
}

func runWithPool(ctx context.Context, db *pgxpool.Pool) error {
	if err := setupTables(ctx, db); err != nil {
		return err
	}

	eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
	snapshotStore, err := snapshotpostgres.NewStore(snapshotpostgres.DefaultStoreConfig())
	if err != nil {
		return fmt.Errorf("create snapshot store: %w", err)
	}

	hmacKey, err := newRandomKey()
	if err != nil {
		return err
	}

	deps := &exampleDeps{
		db:            db,
		eventStore:    eventStore,
		snapshotStore: snapshotStore,
		hmacKey:       hmacKey,
	}

	// Unique stream ID per run avoids mutating or truncating shared tables.
	userID := uuid.New().String()

	if err := runLifecycleSteps(ctx, deps, userID); err != nil {
		return err
	}
	if err := stepSchemaUpcastWithTransformers(ctx, deps, userID); err != nil {
		return err
	}
	if err := stepMissingUpcasterFallback(ctx, deps, userID); err != nil {
		return err
	}
	if err := stepCorruptAndFatalHandling(ctx, deps); err != nil {
		return err
	}
	if err := stepVersionParityGuard(ctx, deps, userID); err != nil {
		return err
	}
	return stepDeleteSnapshots(ctx, deps, userID)
}

func runLifecycleSteps(ctx context.Context, deps *exampleDeps, userID string) error {
	gz, err := snapshot.Gzip()
	if err != nil {
		return fmt.Errorf("create gzip transformer: %w", err)
	}

	repoCfg := newUserRepoConfig(repoOptions{
		schemaVersion:          1,
		skipStreamVerification: true,
		transformers:           []snapshot.PayloadTransformer{gz, newHMACMetaTransformer(deps.hmacKey)},
	})
	repo, err := snapshot.NewRepository(deps.eventStore, deps.snapshotStore, repoCfg)
	if err != nil {
		return fmt.Errorf("create v1 snapshot repository: %w", err)
	}

	if stepErr := stepLoadEmpty(ctx, deps.db, repo, userID); stepErr != nil {
		return stepErr
	}

	currVer, err := stepCreateUser(ctx, deps.db, deps.eventStore, userID)
	if err != nil {
		return err
	}

	if appendErr := stepAppendEmailChanges(ctx, deps.db, deps.eventStore, userID, currVer); appendErr != nil {
		return appendErr
	}

	currVer, err = stepSaveSnapshotWithPolicy(ctx, deps.db, deps.eventStore, repo, userID)
	if err != nil {
		return err
	}

	currVer, err = stepAppendNameChanges(ctx, deps.db, deps.eventStore, userID, currVer)
	if err != nil {
		return err
	}

	return stepVerifySnapshotHit(ctx, deps.db, repo, userID, currVer)
}

func newRandomKey() ([]byte, error) {
	key := make([]byte, sha256.Size)
	if _, err := rand.Read(key); err != nil {
		return nil, fmt.Errorf("generate example HMAC key: %w", err)
	}
	return key, nil
}

type repoOptions struct {
	upcasters              map[int]snapshot.Upcaster
	onSnapshotRejected     func(ctx context.Context, streamID string, reason string, err error)
	isFatalError           func(err error) bool
	transformers           []snapshot.PayloadTransformer
	schemaVersion          int
	failOnCorruptSnapshot  bool
	skipStreamVerification bool
}

func newUserRepoConfig(opts repoOptions) snapshot.RepositoryConfig[*User] {
	return snapshot.RepositoryConfig[*User]{
		StreamType:    streamTypeUser,
		SchemaVersion: opts.schemaVersion,
		Initializer: func(id string) *User {
			return &User{ID: id}
		},
		ApplyBatch: applyUserEvents,
		Codec:      snapshot.JSON[*User](),
		Version: func(u *User) int64 {
			return u.Version
		},
		Upcasters:              opts.upcasters,
		Transformers:           opts.transformers,
		OnSnapshotRejected:     opts.onSnapshotRejected,
		IsFatalError:           opts.isFatalError,
		FailOnCorruptSnapshot:  opts.failOnCorruptSnapshot,
		SkipStreamVerification: opts.skipStreamVerification,
	}
}

// newHMACMetaTransformer returns a FuncTransformer that prepends an HMAC-SHA256 tag
// authenticating both PayloadMeta and the payload bytes. On Load, Repository passes
// meta.SchemaVersion equal to the persisted snapshot row's schema version before upcasting.
func newHMACMetaTransformer(key []byte) snapshot.PayloadTransformer {
	return snapshot.FuncTransformer(
		func(_ context.Context, _ pgx.Tx, meta snapshot.PayloadMeta, payload []byte) ([]byte, error) {
			tag := computeMetaHMAC(key, meta, payload)
			out := make([]byte, len(tag)+len(payload))
			copy(out, tag)
			copy(out[len(tag):], payload)
			return out, nil
		},
		func(_ context.Context, _ pgx.Tx, meta snapshot.PayloadMeta, payload []byte) ([]byte, error) {
			if len(payload) < sha256.Size {
				return nil, fmt.Errorf("%w: truncated authenticated payload (%d bytes)", snapshot.ErrCorruptSnapshot, len(payload))
			}
			tag := payload[:sha256.Size]
			body := payload[sha256.Size:]
			expected := computeMetaHMAC(key, meta, body)
			if !hmac.Equal(tag, expected) {
				return nil, fmt.Errorf("%w: HMAC mismatch for stream %s/%s schema v%d",
					snapshot.ErrCorruptSnapshot, meta.StreamType, meta.StreamID, meta.SchemaVersion)
			}
			return bytes.Clone(body), nil
		},
	)
}

func computeMetaHMAC(key []byte, meta snapshot.PayloadMeta, payload []byte) []byte {
	mac := hmac.New(sha256.New, key)
	// Length-prefix variable-length strings so distinct coordinates cannot collide.
	_, _ = fmt.Fprintf(mac, "%d:%s\x00%d:%s\x00%d\x00%d\x00",
		len(meta.StreamType), meta.StreamType,
		len(meta.StreamID), meta.StreamID,
		meta.StreamVersion,
		meta.SchemaVersion,
	)
	_, _ = mac.Write(payload)
	return mac.Sum(nil)
}

func upcastUserV1ToV2(fromSchemaVersion int, payload []byte) ([]byte, error) {
	if fromSchemaVersion != 1 {
		return nil, fmt.Errorf("expected source schema version 1, got %d", fromSchemaVersion)
	}
	var raw map[string]any
	if err := json.Unmarshal(payload, &raw); err != nil {
		return nil, fmt.Errorf("unmarshal v1 snapshot: %w", err)
	}
	if _, exists := raw["tier"]; !exists {
		raw["tier"] = "standard"
	}
	out, err := json.Marshal(raw)
	if err != nil {
		return nil, fmt.Errorf("marshal v2 snapshot: %w", err)
	}
	return out, nil
}

func applyUserEvents(_ context.Context, _ pgx.Tx, u *User, events []store.PersistedEvent) (*User, error) {
	for i := range events {
		var err error
		u, err = applyUserEvent(u, &events[i])
		if err != nil {
			return nil, err
		}
	}
	return u, nil
}

func applyUserEvent(u *User, event *store.PersistedEvent) (*User, error) {
	fmt.Printf("  [Apply Event] Replaying %s v%d (stream v%d)\n", event.EventType, event.EventVersion, event.StreamVersion)
	switch event.EventType {
	case "UserCreated":
		var payload UserCreated
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			return nil, fmt.Errorf("unmarshal UserCreated: %w", err)
		}
		u.Name = payload.Name
		u.Email = payload.Email
	case "UserEmailChanged":
		var payload UserEmailChanged
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			return nil, fmt.Errorf("unmarshal UserEmailChanged: %w", err)
		}
		u.Email = payload.Email
	case "UserNameChanged":
		var payload UserNameChanged
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			return nil, fmt.Errorf("unmarshal UserNameChanged: %w", err)
		}
		u.Name = payload.Name
	default:
		return nil, fmt.Errorf("unknown user event type %q (stream v%d)", event.EventType, event.StreamVersion)
	}
	u.Version = event.StreamVersion
	return u, nil
}

func newUserEvent(userID, eventType string, payload any) (store.Event, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return store.Event{}, fmt.Errorf("marshal %s: %w", eventType, err)
	}
	return store.Event{
		StreamType:   streamTypeUser,
		StreamID:     userID,
		EventID:      uuid.New(),
		EventType:    eventType,
		EventVersion: defaultEventVersion,
		Payload:      raw,
		CreatedAt:    time.Now(),
	}, nil
}

func stepLoadEmpty(ctx context.Context, db *pgxpool.Pool, repo *snapshot.Repository[*User], userID string) error {
	fmt.Println("\n--- Step 1: Loading non-existent User ---")
	tx, err := db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer func() {
		//nolint:errcheck // best-effort rollback on read-only tx
		_ = tx.Rollback(ctx)
	}()

	res, err := repo.Load(ctx, tx, userID)
	if err != nil {
		return fmt.Errorf("load empty user: %w", err)
	}

	fmt.Printf("Loaded state: %+v, version: %d, snapshotHit: %v\n", res.State, res.StreamVersion, res.SnapshotHit)
	return nil
}

func stepCreateUser(ctx context.Context, db *pgxpool.Pool, eventStore *storepostgres.Store, userID string) (int64, error) {
	fmt.Println("\n--- Step 2: Appending UserCreated event (EventVersion=1) ---")
	ev, err := newUserEvent(userID, "UserCreated", UserCreated{Name: "Alice", Email: "alice@example.com"})
	if err != nil {
		return 0, err
	}

	tx, err := db.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("begin tx: %w", err)
	}
	defer func() {
		//nolint:errcheck // best-effort rollback after commit or failure
		_ = tx.Rollback(ctx)
	}()

	result, err := eventStore.Append(ctx, tx, store.NoStream(), []store.Event{ev})
	if err != nil {
		return 0, fmt.Errorf("append UserCreated: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("commit UserCreated: %w", err)
	}

	fmt.Printf("Created User version: %d\n", result.ToVersion())
	return result.ToVersion(), nil
}

func stepAppendEmailChanges(
	ctx context.Context,
	db *pgxpool.Pool,
	eventStore *storepostgres.Store,
	userID string,
	currVer int64,
) error {
	fmt.Println("\n--- Step 3: Appending email changes (v2 -> v4) ---")
	tx, err := db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer func() {
		//nolint:errcheck // best-effort rollback after commit or failure
		_ = tx.Rollback(ctx)
	}()

	emails := []string{"alice.smith@example.com", "alice.s@example.com", "alice.s.work@example.com"}
	for _, email := range emails {
		ev, buildErr := newUserEvent(userID, "UserEmailChanged", UserEmailChanged{Email: email})
		if buildErr != nil {
			return buildErr
		}
		res, appendErr := eventStore.Append(ctx, tx, store.Exact(currVer), []store.Event{ev})
		if appendErr != nil {
			return fmt.Errorf("append v%d: %w", currVer+1, appendErr)
		}
		currVer = res.ToVersion()
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit email changes: %w", err)
	}
	fmt.Printf("User is now at version: %d\n", currVer)
	return nil
}

func stepSaveSnapshotWithPolicy(
	ctx context.Context,
	db *pgxpool.Pool,
	eventStore *storepostgres.Store,
	repo *snapshot.Repository[*User],
	userID string,
) (int64, error) {
	fmt.Println("\n--- Step 4: Appending v5, evaluating Policy, and saving snapshot ---")
	tx, err := db.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("begin tx: %w", err)
	}
	defer func() {
		//nolint:errcheck // best-effort rollback after commit or failure
		_ = tx.Rollback(ctx)
	}()

	res, err := repo.Load(ctx, tx, userID)
	if err != nil {
		return 0, fmt.Errorf("load before snapshot: %w", err)
	}

	ev, err := newUserEvent(userID, "UserEmailChanged", UserEmailChanged{Email: "alice.smith.hq@example.com"})
	if err != nil {
		return 0, err
	}

	appendRes, err := eventStore.Append(ctx, tx, store.Exact(res.StreamVersion), []store.Event{ev})
	if err != nil {
		return 0, fmt.Errorf("append v5: %w", err)
	}

	// Re-apply committed appendRes.Events through the single replay path instead of mutating fields directly.
	user, err := applyUserEvents(ctx, tx, res.State, appendRes.Events)
	if err != nil {
		return 0, fmt.Errorf("apply appended events: %w", err)
	}

	every5, err := snapshot.EveryNEvents(5)
	if err != nil {
		return 0, fmt.Errorf("create EveryNEvents policy: %w", err)
	}
	shouldSnap, err := res.ShouldSnapshot(every5, int64(len(appendRes.Events)))
	if err != nil {
		return 0, fmt.Errorf("evaluate EveryNEvents policy: %w", err)
	}
	neverSnap, err := res.ShouldSnapshot(snapshot.Never(), int64(len(appendRes.Events)))
	if err != nil {
		return 0, fmt.Errorf("evaluate Never policy: %w", err)
	}
	fmt.Printf("Policy check: EveryNEvents(5)=%v, Never()=%v\n", shouldSnap, neverSnap)

	if shouldSnap {
		// SkipStreamVerification is enabled because Save runs in the same tx immediately after Append.
		if err := repo.Save(ctx, tx, userID, appendRes.ToVersion(), user); err != nil {
			return 0, fmt.Errorf("save snapshot: %w", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("commit snapshot: %w", err)
	}

	fmt.Printf("Snapshot saved at v%d with state: %+v\n", appendRes.ToVersion(), user)
	return appendRes.ToVersion(), nil
}

func stepAppendNameChanges(
	ctx context.Context,
	db *pgxpool.Pool,
	eventStore *storepostgres.Store,
	userID string,
	currVer int64,
) (int64, error) {
	fmt.Println("\n--- Step 5: Appending name changes (v6 & v7) without saving a snapshot ---")
	tx, err := db.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("begin tx: %w", err)
	}
	defer func() {
		//nolint:errcheck // best-effort rollback after commit or failure
		_ = tx.Rollback(ctx)
	}()

	for _, name := range []string{"Alice S.", "Alice Smith"} {
		ev, buildErr := newUserEvent(userID, "UserNameChanged", UserNameChanged{Name: name})
		if buildErr != nil {
			return 0, buildErr
		}
		resAppend, appendErr := eventStore.Append(ctx, tx, store.Exact(currVer), []store.Event{ev})
		if appendErr != nil {
			return 0, fmt.Errorf("append name change: %w", appendErr)
		}
		currVer = resAppend.ToVersion()
	}

	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("commit name changes: %w", err)
	}
	fmt.Printf("User is now at version: %d (snapshot remains at v5)\n", currVer)
	return currVer, nil
}

func stepVerifySnapshotHit(
	ctx context.Context,
	db *pgxpool.Pool,
	repo *snapshot.Repository[*User],
	userID string,
	expectedVer int64,
) error {
	fmt.Println("\n--- Step 6: Loading User (uses v5 snapshot, replays v6 & v7) ---")
	tx, err := db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer func() {
		//nolint:errcheck // best-effort rollback on read-only tx
		_ = tx.Rollback(ctx)
	}()

	res, err := repo.Load(ctx, tx, userID)
	if err != nil {
		return fmt.Errorf("load from snapshot: %w", err)
	}

	fmt.Printf("Rehydrated state: %+v, version: %d (hit=%v, replayed=%d, expected=%d)\n",
		res.State, res.StreamVersion, res.SnapshotHit, res.EventsReplayed, expectedVer)
	return nil
}

func stepSchemaUpcastWithTransformers(ctx context.Context, deps *exampleDeps, userID string) error {
	fmt.Println("\n--- Step 7: Upcasting v1 snapshot -> v2 with GzipWithMaxBytes + HMAC PayloadMeta ---")
	gzBounded, err := snapshot.GzipWithMaxBytes(gzip.BestSpeed, maxDecompressedBytes)
	if err != nil {
		return fmt.Errorf("create bounded gzip transformer: %w", err)
	}

	repoV2, err := snapshot.NewRepository(deps.eventStore, deps.snapshotStore, newUserRepoConfig(repoOptions{
		schemaVersion: 2,
		upcasters:     map[int]snapshot.Upcaster{1: upcastUserV1ToV2},
		transformers:  []snapshot.PayloadTransformer{gzBounded, newHMACMetaTransformer(deps.hmacKey)},
	}))
	if err != nil {
		return fmt.Errorf("create v2 snapshot repository: %w", err)
	}

	tx, err := deps.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer func() {
		//nolint:errcheck // best-effort rollback on read-only tx
		_ = tx.Rollback(ctx)
	}()

	res, err := repoV2.Load(ctx, tx, userID)
	if err != nil {
		return fmt.Errorf("load with v1->v2 upcaster: %w", err)
	}

	fmt.Printf("Upcasted state: %+v (hit=%v, upcasted=%v, rawSchema=%d, replayed=%d)\n",
		res.State, res.SnapshotHit, res.Upcasted, res.SnapshotSchemaVersion, res.EventsReplayed)
	return nil
}

func stepMissingUpcasterFallback(ctx context.Context, deps *exampleDeps, userID string) error {
	fmt.Println("\n--- Step 8: Schema v3 without upcaster (falls back to full replay) ---")
	var rejectedReason string
	repoV3, err := snapshot.NewRepository(deps.eventStore, deps.snapshotStore, newUserRepoConfig(repoOptions{
		schemaVersion: 3,
		onSnapshotRejected: func(_ context.Context, _ string, reason string, _ error) {
			rejectedReason = reason
		},
	}))
	if err != nil {
		return fmt.Errorf("create v3 snapshot repository: %w", err)
	}

	tx, err := deps.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer func() {
		//nolint:errcheck // best-effort rollback on read-only tx
		_ = tx.Rollback(ctx)
	}()

	res, err := repoV3.Load(ctx, tx, userID)
	if err != nil {
		return fmt.Errorf("load with missing upcaster: %w", err)
	}

	fmt.Printf("Fallback state: %+v (hit=%v, replayed=%d, rejectedReason=%q)\n",
		res.State, res.SnapshotHit, res.EventsReplayed, rejectedReason)
	return nil
}

func stepCorruptAndFatalHandling(ctx context.Context, deps *exampleDeps) error {
	fmt.Println("\n--- Step 9: Corrupt snapshot handling & IsFatalError ---")
	corruptUserID := uuid.New().String()
	ver, err := stepCreateUser(ctx, deps.db, deps.eventStore, corruptUserID)
	if err != nil {
		return err
	}

	tx, err := deps.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer func() {
		//nolint:errcheck // best-effort rollback after commit or failure
		_ = tx.Rollback(ctx)
	}()

	// Write a deliberately unreadable payload to exercise rejection paths.
	if putErr := deps.snapshotStore.Put(ctx, tx, &snapshot.Snapshot{
		StreamType:    streamTypeUser,
		StreamID:      corruptUserID,
		StreamVersion: ver,
		SchemaVersion: 1,
		Payload:       []byte("not-gzip-or-json"),
	}); putErr != nil {
		return fmt.Errorf("put corrupt snapshot: %w", putErr)
	}
	if commitErr := tx.Commit(ctx); commitErr != nil {
		return fmt.Errorf("commit corrupt snapshot: %w", commitErr)
	}

	if err := runCorruptRecoveryCheck(ctx, deps, corruptUserID); err != nil {
		return err
	}
	if err := runFailOnCorruptCheck(ctx, deps, corruptUserID); err != nil {
		return err
	}
	return runFatalErrorCheck(ctx, deps, corruptUserID)
}

func runCorruptRecoveryCheck(ctx context.Context, deps *exampleDeps, userID string) error {
	gz, err := snapshot.Gzip()
	if err != nil {
		return err
	}
	var rejectedReason string
	repo, err := snapshot.NewRepository(deps.eventStore, deps.snapshotStore, newUserRepoConfig(repoOptions{
		schemaVersion: 1,
		transformers:  []snapshot.PayloadTransformer{gz},
		onSnapshotRejected: func(_ context.Context, _ string, reason string, _ error) {
			rejectedReason = reason
		},
	}))
	if err != nil {
		return err
	}

	tx, err := deps.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() {
		//nolint:errcheck // best-effort rollback on read-only tx
		_ = tx.Rollback(ctx)
	}()

	res, err := repo.Load(ctx, tx, userID)
	if err != nil {
		return fmt.Errorf("resilient load failed: %w", err)
	}
	fmt.Printf("Resilient mode recovered: hit=%v, replayed=%d, reason=%q\n",
		res.SnapshotHit, res.EventsReplayed, rejectedReason)
	return nil
}

func runFailOnCorruptCheck(ctx context.Context, deps *exampleDeps, userID string) error {
	gz, err := snapshot.Gzip()
	if err != nil {
		return err
	}
	repo, err := snapshot.NewRepository(deps.eventStore, deps.snapshotStore, newUserRepoConfig(repoOptions{
		schemaVersion:         1,
		transformers:          []snapshot.PayloadTransformer{gz},
		failOnCorruptSnapshot: true,
	}))
	if err != nil {
		return err
	}

	tx, err := deps.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() {
		//nolint:errcheck // best-effort rollback on read-only tx
		_ = tx.Rollback(ctx)
	}()

	_, err = repo.Load(ctx, tx, userID)
	fmt.Printf("FailOnCorruptSnapshot=true returned ErrCorruptSnapshot: %v\n", errors.Is(err, snapshot.ErrCorruptSnapshot))
	return nil
}

func runFatalErrorCheck(ctx context.Context, deps *exampleDeps, userID string) error {
	failingKeyTransformer := snapshot.FuncTransformer(
		func(_ context.Context, _ pgx.Tx, _ snapshot.PayloadMeta, payload []byte) ([]byte, error) {
			return payload, nil
		},
		func(_ context.Context, _ pgx.Tx, _ snapshot.PayloadMeta, _ []byte) ([]byte, error) {
			return nil, errExampleKeyUnavailable
		},
	)
	rejectedCalled := false
	repo, err := snapshot.NewRepository(deps.eventStore, deps.snapshotStore, newUserRepoConfig(repoOptions{
		schemaVersion: 1,
		transformers:  []snapshot.PayloadTransformer{failingKeyTransformer},
		isFatalError: func(err error) bool {
			return errors.Is(err, errExampleKeyUnavailable)
		},
		onSnapshotRejected: func(_ context.Context, _ string, _ string, _ error) {
			rejectedCalled = true
		},
	}))
	if err != nil {
		return err
	}

	tx, err := deps.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() {
		//nolint:errcheck // best-effort rollback on read-only tx
		_ = tx.Rollback(ctx)
	}()

	_, err = repo.Load(ctx, tx, userID)
	fmt.Printf("IsFatalError propagated=%v, OnSnapshotRejected called=%v\n",
		errors.Is(err, errExampleKeyUnavailable), rejectedCalled)
	return nil
}

func stepVersionParityGuard(ctx context.Context, deps *exampleDeps, userID string) error {
	fmt.Println("\n--- Step 10: Version parity guard rejects mismatched state version ---")
	repo, err := snapshot.NewRepository(deps.eventStore, deps.snapshotStore, newUserRepoConfig(repoOptions{
		schemaVersion: 1,
	}))
	if err != nil {
		return err
	}

	tx, err := deps.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() {
		//nolint:errcheck // best-effort rollback on read-only tx
		_ = tx.Rollback(ctx)
	}()

	staleUser := &User{ID: userID, Name: "Alice", Email: "alice@example.com", Version: 1}
	saveErr := repo.Save(ctx, tx, userID, 7, staleUser)
	fmt.Printf("Version parity guard rejected stale save: %v\n", saveErr)
	return nil
}

func stepDeleteSnapshots(ctx context.Context, deps *exampleDeps, userID string) error {
	fmt.Println("\n--- Step 11: Deleting all snapshot schema versions via Store.Delete ---")
	tx, err := deps.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() {
		//nolint:errcheck // best-effort rollback after commit or failure
		_ = tx.Rollback(ctx)
	}()

	if err := deps.snapshotStore.Delete(ctx, tx, streamTypeUser, userID); err != nil {
		return fmt.Errorf("delete snapshots: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit delete snapshots: %w", err)
	}

	fmt.Println("Deleted all persisted snapshots for stream", userID)
	return nil
}

func loadSnapshotMigrationSQL() (string, error) {
	files, err := fs.Glob(snapshotmigrations.FS, "*.sql")
	if err != nil {
		return "", fmt.Errorf("list embedded snapshot migrations: %w", err)
	}
	if len(files) == 0 {
		return "", fmt.Errorf("no embedded SQL migrations found in snapshot/migrations.FS")
	}
	slices.Sort(files)

	var combined strings.Builder
	for _, name := range files {
		raw, readErr := fs.ReadFile(snapshotmigrations.FS, name)
		if readErr != nil {
			return "", fmt.Errorf("read embedded snapshot migration %q: %w", name, readErr)
		}
		combined.Write(raw)
		combined.WriteByte('\n')
	}
	return combined.String(), nil
}

func setupTables(ctx context.Context, db *pgxpool.Pool) error {
	eventStoreSchema, err := storemigrations.SQL(&storemigrations.Config{})
	if err != nil {
		return fmt.Errorf("generate event store schema: %w", err)
	}
	snapshotSchema, err := loadSnapshotMigrationSQL()
	if err != nil {
		return err
	}

	fmt.Println("Setting up Postgres schemas if they do not exist...")

	tx, err := db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin setup tx: %w", err)
	}
	defer func() {
		//nolint:errcheck // best-effort rollback after commit or failure
		_ = tx.Rollback(ctx)
	}()

	if _, err := tx.Exec(ctx, eventStoreSchema); err != nil {
		return fmt.Errorf("create event store tables: %w", err)
	}
	if _, err := tx.Exec(ctx, snapshotSchema); err != nil {
		return fmt.Errorf("create snapshot tables: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit setup: %w", err)
	}
	return nil
}
