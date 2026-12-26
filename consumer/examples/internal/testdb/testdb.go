//go:build integration

// Package testdb manages an ephemeral PostgreSQL database for consumer example integration tests.
package testdb

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
)

const (
	defaultDB   = "eventsalsa_consumer_examples"
	defaultUser = "postgres"
	defaultPass = "postgres"
	pollEvery   = 50 * time.Millisecond
)

// RunMain starts a PostgreSQL 16 testcontainer unless TESTCONTAINERS=false is set,
// exports POSTGRES_* environment variables for OpenPool and ConnString, executes m.Run,
// and terminates the container on exit.
func RunMain(m *testing.M) int {
	if os.Getenv("TESTCONTAINERS") == "false" {
		return m.Run()
	}

	ctx := context.Background()
	container, err := postgres.Run(ctx,
		"postgres:16-alpine",
		postgres.WithDatabase(defaultDB),
		postgres.WithUsername(defaultUser),
		postgres.WithPassword(defaultPass),
		postgres.BasicWaitStrategies(),
	)
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to start postgres testcontainer: %v\n", err)
		return 1
	}

	host, err := container.Host(ctx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to get postgres container host: %v\n", err)
		_ = container.Terminate(ctx)
		return 1
	}

	port, err := container.MappedPort(ctx, "5432/tcp")
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to get postgres container port: %v\n", err)
		_ = container.Terminate(ctx)
		return 1
	}

	_ = os.Setenv("POSTGRES_HOST", host)
	_ = os.Setenv("POSTGRES_PORT", port.Port())
	_ = os.Setenv("POSTGRES_USER", defaultUser)
	_ = os.Setenv("POSTGRES_PASSWORD", defaultPass)
	_ = os.Setenv("POSTGRES_DB", defaultDB)

	code := m.Run()

	if termErr := container.Terminate(ctx); termErr != nil {
		fmt.Fprintf(os.Stderr, "failed to terminate postgres testcontainer: %v\n", termErr)
	}
	return code
}

// ConnString returns a PostgreSQL URI built from POSTGRES_* environment variables.
func ConnString() string {
	host := envOrDefault("POSTGRES_HOST", "localhost")
	port := envOrDefault("POSTGRES_PORT", "5432")
	user := envOrDefault("POSTGRES_USER", defaultUser)
	pass := envOrDefault("POSTGRES_PASSWORD", defaultPass)
	db := envOrDefault("POSTGRES_DB", defaultDB)

	u := &url.URL{
		Scheme:   "postgres",
		User:     url.UserPassword(user, pass),
		Host:     net.JoinHostPort(host, port),
		Path:     "/" + db,
		RawQuery: "sslmode=disable",
	}
	return u.String()
}

// OpenPool connects a pgxpool.Pool to the test database and registers Close with t.Cleanup.
func OpenPool(t testing.TB, maxConns int32) *pgxpool.Pool {
	t.Helper()

	ctx := context.Background()
	cfg, err := pgxpool.ParseConfig(ConnString())
	if err != nil {
		t.Fatalf("parse postgres config: %v", err)
	}
	cfg.MaxConns = maxConns

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("connect postgres pool: %v", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		t.Fatalf("ping postgres pool: %v", err)
	}

	t.Cleanup(pool.Close)
	return pool
}

// WaitFor polls fn until it returns nil or timeout expires.
func WaitFor(t testing.TB, timeout time.Duration, fn func() error) {
	t.Helper()

	deadline := time.Now().Add(timeout)
	var lastErr error
	for time.Now().Before(deadline) {
		if err := fn(); err == nil {
			return
		} else {
			lastErr = err
		}
		time.Sleep(pollEvery)
	}
	t.Fatalf("timed out after %s waiting for condition: %v", timeout, lastErr)
}

func envOrDefault(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}
