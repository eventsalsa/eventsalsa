---
name: eventsalsa-github-ci
addon: github-ci
summary: GitHub Actions CI & Security gates (fmt, lint, go-arch-lint, check-events, choreo verify/diff, gosec, SHA pinning)
description: Configure least-privilege GitHub Actions workflows automating lint, tests, architecture/event gates, and security scans.
---

# GitHub Actions CI & Security Workflows

Conventions for automating repository CI, schema compatibility, choreography PR diffs, and security gates.

1. **Core CI gates (`GOTOOLCHAIN: local`, matching `go.mod`):** Verify formatting with `test -z "$(gofmt -l .)"`, run `go vet ./...` and `golangci-lint`, run `go test -race -count=1 ./...` (alongside `-tags=integration` vet and test runs when PostgreSQL integration suites exist), and enforce `go-arch-lint check` (pinning `github.com/fe3dback/go-arch-lint@v1.19.3` or newer compatible with Go `1.27+`, without setting `deepScan: false`; pass `-C <service>` / nested module paths in monorepos).
2. **Contract, schema & choreography PR gates (when enabled):** On pull requests with full history (`fetch-depth: 0`), materialize base specs/traces from the PR base branch and run `buf lint` / `buf breaking`, `forge check-events -dir . -against <base>`, `choreo lint -strict -base <base-specs> <specs>`, `choreo verify -spec <specs> -trace <trace.json>`, `choreo diff -base ... -head ...`, and `choreo check -diff ... -fail-on-removed-contracts`.
3. **Security & pinning:** Run `gosec -exclude-generated ./...` when `*.pb.go` files exist (`gosec ./...` otherwise) and `govulncheck ./...` under `permissions: contents: read`. Configure `go-version-file: go.mod` (or the nested service `go.mod` path in monorepos) and pin third-party GitHub Actions to full **40-character commit SHAs** (`# vX.Y.Z`).
