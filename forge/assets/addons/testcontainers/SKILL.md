---
name: eventsalsa-testcontainers
addon: testcontainers
summary: Real PostgreSQL integration suites via testcontainers-go, pool sizing, and gopls build tags
description: Run real PostgreSQL integration tests with shared container lifecycles and sufficient pool headroom.
---

# PostgreSQL Integration Suites (`testcontainers-go`)

Conventions for end-to-end integration tests backed by real PostgreSQL containers.

1. **Build tags & test isolation:** Gate live DB suites behind `//go:build integration` in an `integration_test/` package (`gopls` `"buildFlags": ["-tags=integration"]` enables IDE navigation) using `testcontainers-go/modules/postgres`.
2. **Shared container & pool sizing:** Start one PostgreSQL container in `TestMain` (isolating tests via truncated tables, schemas, or per-test databases) and terminate it after `m.Run()`. Size test `pgxpool` `MaxConns` high enough for concurrent `consumer.Daemon`s under low `GOMAXPROCS` (`>= NumDaemons * (1 + max concurrent handlers) + Headroom`).
3. **Behavioral scenario driving:** Exercise real authenticated public entrypoints and await observable state rather than testing internal queues inside scenario suites.
