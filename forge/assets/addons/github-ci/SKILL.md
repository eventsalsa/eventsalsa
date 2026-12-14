---
name: eventsalsa-github-ci
addon: github-ci
summary: GitHub Actions CI & Security gates (fmt, lint, check-arch, check-events, choreo verify/diff, gosec, SHA pinning)
description: Configure least-privilege GitHub Actions workflows automating lint, tests, architecture/event gates, and security scans.
---

# GitHub Actions CI & Security Workflows

Enable when automating repository CI, schema compatibility, choreography PR diffs, and security gates.

1. **Core CI gates (`GOTOOLCHAIN: local`, matching `go.mod`):** Run `gofmt -l .`, `go vet ./...` (plus `-tags=integration`), `golangci-lint`, `go test -race -count=1 ./...`, and `forge check-arch -dir .` (`FORGE001`–`FORGE006`), plus `-tags=integration` suites when PostgreSQL tests are present.
2. **Contract, schema & choreography PR gates (when enabled):** On pull requests with full history (`fetch-depth: 0`), run `buf lint`/`buf breaking`, `forge check-events -dir . -against <base>`, `choreo lint -strict -base <base-specs> <specs>`, `choreo verify -spec <specs> -trace <trace.json>`, `choreo diff -base ... -head ...`, and `choreo check -diff ... -fail-on-removed-contracts`.
3. **Security & pinning:** Run `gosec ./...` (or `-exclude-generated` with generated `*.pb.go` files) and `govulncheck ./...` under `permissions: contents: read`. Pin third-party GitHub Actions to full **40-character commit SHAs** (`# vX.Y.Z`) and resolve current Go/action versions dynamically.
