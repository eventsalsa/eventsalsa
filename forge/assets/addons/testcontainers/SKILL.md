---
name: eventsalsa-testcontainers
addon: testcontainers
summary: Purpose-driven PostgreSQL integration suites via testcontainers-go and scenario-pure CHOREO_TRACE_OUT
description: PostgreSQL integration test harnesses using testcontainers-go with shared containers, pool sizing, and scenario-pure traces.
---

# Optional Add-On: `testcontainers-go` PostgreSQL Integration Suites (`testcontainers`)

Run real PostgreSQL end-to-end tests cleanly using `testcontainers-go` with zero mock databases while keeping build times fast and `CHOREO_TRACE_OUT` traces scenario-pure.

## 1. File Organization & Build Tags

- Tag real-database suites with `//go:build integration` inside `integration_test/` (`helpers_test.go`, `trace_wiring_test.go`, `spec_conformance_test.go`, `scenarios_test.go`, `upcasting_test.go`).
- Configure editor `gopls` (`buildFlags: ["-tags=integration"]`) so jump-to-definition works seamlessly in integration test files.
- Resolve `github.com/testcontainers/testcontainers-go` dynamically from `go.mod` when adding the dependency rather than hardcoding image/library versions.

## 2. Shared Container & Pool Discipline

1. **Single Shared Container Per Package (`TestMain`)**:
   - Start one PostgreSQL container per test binary in `TestMain` (creating isolated per-test databases or schemas if needed) and tear it down via `Terminate` cleanly after `m.Run()`.
2. **Multi-Daemon Pool Sizing**:
   - Under constrained CPU (`GOMAXPROCS=2`), `pgxpool`'s default `MaxConns` (`max(4, NumCPU)=4`) can starve when multiple `consumer.Daemon`s run concurrently alongside HTTP/CQRS calls. Configure `MaxConns >= 24` in the integration test pool config.

## 3. Purpose-Driven Scenario Design vs. Persistence Checks

- **Entrypoint-only scenarios (`scenarios_test.go`)**: Exercise only HTTP/CQRS public entrypoints and await observable read-model queries (`query.Bus`)—never inspect internal broker queues or turn scenarios into stateful unit tests.
- **Scenario-pure traces**: Only attach `choreo/trace` (`testRecorder`) to scenarios declared in `.choreo` `scenario` blocks. Run edge/historical replay/upcasting/crypto-shredding tests (`upcasting_test.go`) **untraced** (`bootstrap.Hooks{}`) so `CHOREO_TRACE_OUT` validates cleanly via `choreo verify`.
