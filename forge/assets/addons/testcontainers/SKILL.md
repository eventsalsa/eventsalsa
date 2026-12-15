---
name: eventsalsa-testcontainers
addon: testcontainers
summary: Real PostgreSQL integration suites via testcontainers-go, pool sizing, and gopls tags
description: Run real PostgreSQL integration tests with shared container lifecycles, sufficient pool limits, and pure scenario traces.
---

# PostgreSQL Integration Suites (`testcontainers-go`)

Conventions for end-to-end integration tests backed by real PostgreSQL containers.

1. **Build tags & IDE navigation:** Gate live DB suites behind `//go:build integration` in an `integration_test/` package and configure Go language servers (`gopls` `"buildFlags": ["-tags=integration"]`) so jump-to-definition works seamlessly. Resolve `testcontainers-go` versions from your active `go.mod`.
2. **Shared container & pool sizing:** Start one PostgreSQL container in `TestMain` (isolating tests via truncated tables, schemas, or per-test databases) and terminate it after `m.Run()`. Size test `pgxpool` `MaxConns` high enough for concurrent `consumer.Daemon`s under low `GOMAXPROCS` (`>= NumDaemons * (1 + MaxConcurrentHandlers) + Headroom`).
3. **Scenario purity:** Exercise real authenticated public entrypoints and await observable state rather than testing internal queues inside scenario suites. Run edge historical replay, snapshot recovery, or crypto-shredding persistence suites untraced when exporting `CHOREO_TRACE_OUT` for `choreo verify`.
