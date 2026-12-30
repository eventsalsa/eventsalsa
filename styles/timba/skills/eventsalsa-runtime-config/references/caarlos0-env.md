# Environment Configuration Reference (`caarlos0/env`)

Declarative struct-tag alternative to the pure-stdlib loader in [`references/env-config.md`](env-config.md), backed by `github.com/caarlos0/env/v11`. Call `config.Load()` from `cmd/` (or `bootstrap/`) before opening database pools, brokers, or network listeners, and pass `Secret.Expose()` or narrow sub-structs inward only at the exact dependency that consumes them.

> **Empty-override caveat:** By default, `caarlos0/env` falls back to `envDefault` whenever a variable is explicitly set to `""`. The `rejectEmptyDefaults` helper below inspects `env.GetFieldParamsWithOptions` so empty overrides fail loudly instead of silently adopting defaults, while `defaultConfig()` seeds valid defaults so parse errors on defaulted fields are reported once rather than duplicated by domain validation.

## `internal/config/secret.go`

Store `Secret` by value so `fmt.Stringer`, `fmt.GoStringer`, and `slog.LogValuer` always return `[REDACTED]` in logs, formatted structs, errors, and panics. Implementing `encoding.TextUnmarshaler` on the pointer receiver lets `caarlos0/env` populate `Secret` fields directly while rejecting blank input without embedding raw bytes in errors.

```go
package config

import (
	"errors"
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

// UnmarshalText implements encoding.TextUnmarshaler for declarative env parsing.
// It rejects empty or whitespace-only values without embedding raw bytes and
// preserves non-blank values verbatim.
func (s *Secret) UnmarshalText(text []byte) error {
	raw := string(text)
	if strings.TrimSpace(raw) == "" {
		return errors.New("must not be empty")
	}
	s.value = raw
	return nil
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

Operational tuning knobs declare `envDefault` values matching `defaultConfig()`; required DSNs and cryptographic keys carry `required,notEmpty` and **no** `envDefault`. `LoadWithOptions` accepts `env.Options` for hermetic parallel tests (`env.Options{Environment: ...}`).

```go
package config

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/caarlos0/env/v11"
)

// Config holds representative runtime application settings loaded from the
// process environment.
type Config struct {
	HTTPAddr        string        `env:"HTTP_ADDR" envDefault:":8080"`
	ReadTimeout     time.Duration `env:"READ_TIMEOUT" envDefault:"15s"`
	ShutdownTimeout time.Duration `env:"SHUTDOWN_TIMEOUT" envDefault:"10s"`
	DatabaseURL     Secret        `env:"DATABASE_URL,required,notEmpty"`
	DBMaxConns      int           `env:"DB_MAX_CONNS" envDefault:"16"`
	SigningKey      Secret        `env:"SIGNING_KEY,required,notEmpty"`
	WorkerBatchSize int           `env:"WORKER_BATCH_SIZE" envDefault:"64"`
}

func defaultConfig() Config {
	return Config{
		HTTPAddr:        ":8080",
		ReadTimeout:     15 * time.Second,
		ShutdownTimeout: 10 * time.Second,
		DBMaxConns:      16,
		WorkerBatchSize: 64,
	}
}

// Load parses and validates all runtime configuration from the process environment.
// All parse and validation failures are aggregated via errors.Join.
func Load() (Config, error) {
	return LoadWithOptions(env.Options{})
}

// LoadWithOptions parses and validates runtime configuration using opts.
// Pass env.Options{Environment: map[string]string{...}} in tests for isolation.
func LoadWithOptions(opts env.Options) (Config, error) {
	cfg := defaultConfig()
	var errs []error

	if err := rejectEmptyDefaults(&cfg, opts); err != nil {
		errs = append(errs, err)
	}
	if err := env.ParseWithOptions(&cfg, opts); err != nil {
		errs = append(errs, err)
	}

	cfg.HTTPAddr = strings.TrimSpace(cfg.HTTPAddr)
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

// rejectEmptyDefaults ensures variables with envDefault fail loudly when
// explicitly set to "" instead of silently falling back to their default value.
func rejectEmptyDefaults(cfg *Config, opts env.Options) error {
	params, err := env.GetFieldParamsWithOptions(cfg, opts)
	if err != nil {
		return err
	}

	lookup := os.LookupEnv
	if opts.Environment != nil {
		lookup = func(key string) (string, bool) {
			v, ok := opts.Environment[key]
			return v, ok
		}
	}

	var errs []error
	for _, p := range params {
		if !p.HasDefaultValue {
			continue
		}
		if raw, ok := lookup(p.Key); ok && raw == "" {
			errs = append(errs, fmt.Errorf("%s: must not be empty", p.Key))
		}
	}
	return errors.Join(errs...)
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

Only `bootstrap` and `entrypoints` may import `config`; bounded-context packages (`<ctx>/domain`, `<ctx>/public`, `<ctx>/infra`) and `delivery` must not. Unlike the pure-stdlib reference (where zero-dep `config` is omitted from `deps:`), declare `config: { anyVendorDeps: true }` here so `go-arch-lint` permits importing `github.com/caarlos0/env/v11`.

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
  config:          { anyVendorDeps: true }
  ordering/domain: { mayDependOn: [ordering/domain] }
  ordering/public: { anyVendorDeps: true }
  ordering/infra:  { mayDependOn: [ordering/infra, ordering/domain, ordering/public], anyVendorDeps: true }
  delivery:        { mayDependOn: [ordering/public], anyVendorDeps: true }
  bootstrap:       { mayDependOn: [config, ordering/domain, ordering/public, ordering/infra], anyVendorDeps: true }
  entrypoints:     { mayDependOn: [config, bootstrap, delivery, ordering/public], anyVendorDeps: true }
```

Keep `.env.example` and local Compose environment sections aligned with every variable declared on `Config` (`HTTP_ADDR`, `READ_TIMEOUT`, `SHUTDOWN_TIMEOUT`, `DATABASE_URL`, `DB_MAX_CONNS`, `SIGNING_KEY`, `WORKER_BATCH_SIZE`), using non-secret placeholders only.
