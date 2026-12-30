# Environment Configuration Reference (Pure Go Stdlib)

Zero-dependency reference implementation for `internal/config/` (or `config/`), plus its `.go-arch-lint.yml` (`version: 3`) boundary rule. Call `config.Load()` from `cmd/` (or `bootstrap/`) before opening database pools, brokers, or network listeners, and pass `Secret.Expose()` or narrow sub-structs inward only at the exact dependency that consumes them.

## `internal/config/secret.go`

Store `Secret` by value so `fmt.Stringer`, `fmt.GoStringer`, and `slog.LogValuer` always return `[REDACTED]` in logs, formatted structs, errors, and panics.

```go
package config

import (
	"log/slog"
	"strings"
)

const redactedValue = "[REDACTED]"

// Secret wraps sensitive configuration values so they are redacted when
// formatted or logged. Store Secret by value to prevent nil-pointer panics.
type Secret struct {
	value string
}

// NewSecret wraps raw without logging or modifying it.
func NewSecret(raw string) Secret {
	return Secret{value: raw}
}

// String implements fmt.Stringer.
func (s Secret) String() string {
	return redactedValue
}

// GoString implements fmt.GoStringer.
func (s Secret) GoString() string {
	return redactedValue
}

// LogValue implements slog.LogValuer.
func (s Secret) LogValue() slog.Value {
	return slog.StringValue(redactedValue)
}

// Expose returns the raw secret value. Call only at the wire or client boundary
// that requires it inside bootstrap/.
func (s Secret) Expose() string {
	return s.value
}

// IsEmpty reports whether the wrapped value is empty or whitespace-only.
func (s Secret) IsEmpty() bool {
	return strings.TrimSpace(s.value) == ""
}
```

## `internal/config/config.go`

Operational tuning knobs receive explicit defaults; required DSNs and cryptographic keys carry zero fallback defaults. Parse helpers trim surrounding whitespace (for non-secret fields), reject empty/whitespace-only or malformed overrides instead of silently falling back, and accumulate every error into one `errors.Join` startup failure. Parse helpers return defaults (for non-secret fields) on error solely so `validateTuning` reports each broken key once rather than duplicating messages; `Load` always returns a zero `Config` whenever any error is present.

```go
package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config holds representative runtime application settings loaded from the
// process environment.
type Config struct {
	HTTPAddr        string
	ReadTimeout     time.Duration
	ShutdownTimeout time.Duration
	DatabaseURL     Secret
	DBMaxConns      int
	SigningKey      Secret
	WorkerBatchSize int
}

// Load parses and validates all runtime configuration from environment variables.
// All parse and validation failures are aggregated via errors.Join.
func Load() (Config, error) {
	var errs []error

	cfg := Config{
		HTTPAddr:        envString(&errs, "HTTP_ADDR", ":8080"),
		ReadTimeout:     envDuration(&errs, "READ_TIMEOUT", 15*time.Second),
		ShutdownTimeout: envDuration(&errs, "SHUTDOWN_TIMEOUT", 10*time.Second),
		DatabaseURL:     envRequiredSecret(&errs, "DATABASE_URL"),
		DBMaxConns:      envInt(&errs, "DB_MAX_CONNS", 16),
		SigningKey:      envRequiredSecret(&errs, "SIGNING_KEY"),
		WorkerBatchSize: envInt(&errs, "WORKER_BATCH_SIZE", 64),
	}

	cfg.validateTuning(&errs)
	if len(errs) > 0 {
		return Config{}, errors.Join(errs...)
	}
	return cfg, nil
}

// Validate checks semantic invariants across all Config fields, including
// required secrets, for callers constructing Config directly in tests.
func (c Config) Validate() error {
	var errs []error
	c.validateTuning(&errs)
	if c.DatabaseURL.IsEmpty() {
		errs = append(errs, errors.New("DATABASE_URL: must not be empty"))
	}
	if c.SigningKey.IsEmpty() {
		errs = append(errs, errors.New("SIGNING_KEY: must not be empty"))
	}
	return errors.Join(errs...)
}

func (c Config) validateTuning(errs *[]error) {
	if strings.TrimSpace(c.HTTPAddr) == "" {
		*errs = append(*errs, errors.New("HTTP_ADDR: must not be empty"))
	}
	if c.ReadTimeout <= 0 {
		*errs = append(*errs, errors.New("READ_TIMEOUT: must be > 0"))
	}
	if c.ShutdownTimeout <= 0 {
		*errs = append(*errs, errors.New("SHUTDOWN_TIMEOUT: must be > 0"))
	}
	if c.DBMaxConns <= 0 {
		*errs = append(*errs, errors.New("DB_MAX_CONNS: must be > 0"))
	}
	if c.WorkerBatchSize <= 0 {
		*errs = append(*errs, errors.New("WORKER_BATCH_SIZE: must be > 0"))
	}
}

func envString(errs *[]error, key, def string) string {
	raw, ok := os.LookupEnv(key)
	if !ok {
		return def
	}
	v := strings.TrimSpace(raw)
	if v == "" {
		*errs = append(*errs, fmt.Errorf("%s: must not be empty", key))
		return def
	}
	return v
}

func envRequiredSecret(errs *[]error, key string) Secret {
	raw, ok := os.LookupEnv(key)
	if !ok {
		*errs = append(*errs, fmt.Errorf("%s: required environment variable is not set", key))
		return Secret{}
	}
	if strings.TrimSpace(raw) == "" {
		*errs = append(*errs, fmt.Errorf("%s: must not be empty", key))
		return Secret{}
	}
	return NewSecret(raw)
}

func envInt(errs *[]error, key string, def int) int {
	raw, ok := os.LookupEnv(key)
	if !ok {
		return def
	}
	v := strings.TrimSpace(raw)
	if v == "" {
		*errs = append(*errs, fmt.Errorf("%s: must not be empty", key))
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		*errs = append(*errs, fmt.Errorf("%s: invalid integer %q: %w", key, v, err))
		return def
	}
	return n
}

func envDuration(errs *[]error, key string, def time.Duration) time.Duration {
	raw, ok := os.LookupEnv(key)
	if !ok {
		return def
	}
	v := strings.TrimSpace(raw)
	if v == "" {
		*errs = append(*errs, fmt.Errorf("%s: must not be empty", key))
		return def
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		*errs = append(*errs, fmt.Errorf("%s: invalid duration %q: %w", key, v, err))
		return def
	}
	return d
}
```

## `cmd/server/main.go`

Load and validate configuration before initializing a logger, DI container, database pools, brokers, or network listeners. Write the aggregated, redacted error explicitly to `os.Stderr` before exiting non-zero so startup failures are never swallowed by a muted DI logger or routed solely to `os.Stdout`.

```go
package main

import (
	"fmt"
	"os"

	"example.com/app/internal/config"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "invalid configuration:\n%v\n", err)
		os.Exit(1)
	}

	// Initialize logger, DI container, and bootstrap/ with cfg (or narrow
	// sub-structs) only after validation succeeds.
	_ = cfg
}
```

## `.go-arch-lint.yml` (`version: 3`) Boundary Snippet

Only `bootstrap` and `entrypoints` may import `config`; bounded-context packages (`<ctx>/domain`, `<ctx>/public`, `<ctx>/infra`) and `delivery` must not. Omit stdlib-only `config` from `deps:` because `go-arch-lint` v3 rejects empty `mayDependOn: []`.

```yaml
version: 3
allow: { depOnAnyVendor: false }
excludeFiles: [_test\.go$]

components:
  config:          { in: internal/config/** }
  ordering/domain: { in: internal/ordering/domain/** }
  ordering/public: { in: internal/ordering/public/** }
  ordering/infra:  { in: internal/ordering/infra/** }
  delivery:        { in: internal/delivery/** }
  bootstrap:       { in: internal/bootstrap/** }
  entrypoints:     { in: cmd/** }

deps:
  # Zero-dep stdlib config is omitted from deps: (empty mayDependOn: [] is invalid in v3).
  ordering/domain: { mayDependOn: [ordering/domain] }
  ordering/public: { anyVendorDeps: true }
  ordering/infra:  { mayDependOn: [ordering/infra, ordering/domain, ordering/public], anyVendorDeps: true }
  delivery:        { mayDependOn: [ordering/public], anyVendorDeps: true }
  bootstrap:       { mayDependOn: [config, ordering/domain, ordering/public, ordering/infra], anyVendorDeps: true }
  entrypoints:     { mayDependOn: [config, bootstrap, delivery, ordering/public], anyVendorDeps: true }
```

Keep `.env.example` and local Compose environment sections aligned with every variable read in `Load()` (`HTTP_ADDR`, `READ_TIMEOUT`, `SHUTDOWN_TIMEOUT`, `DATABASE_URL`, `DB_MAX_CONNS`, `SIGNING_KEY`, `WORKER_BATCH_SIZE`), using non-secret placeholders only.
