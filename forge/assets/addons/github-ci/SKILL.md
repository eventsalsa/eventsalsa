---
name: eventsalsa-github-ci
addon: github-ci
summary: GitHub Actions CI, choreo verify/diff PR checks, gosec/govulncheck security gates, and dynamic SHA pinning
description: Production GitHub Actions CI & Security workflows running gofmt, golangci-lint, forge check-arch, choreo verify/diff, and scans.
---

# Optional Add-On: GitHub Actions CI & Choreography Verification (`github-ci`)

Automate architectural, schema, security, and live-trace gates in `.github/workflows/` without hardcoding stale action tags or versions.

## 1. Required Workflow Gates

Organize CI and Security jobs with least-privilege permissions (`permissions: contents: read`):

1. **Static & Architecture Gate:**
   - `gofmt -l .` (fail on any unformatted file) and `go vet ./...` (+ `-tags=integration` vet check).
   - `buf lint` (when Protobuf contracts are used).
   - `forge check-arch -dir .` (`FORGE001`–`FORGE008` clean).
   - `forge check-events -dir .` (`EVENT005` Spec-to-Go domain event parity clean).
   - `choreo fmt` check + `choreo lint -strict -base <origin/main-specs> ./specs`.
   - `golangci-lint run --concurrency=2 --timeout=5m`.
2. **Test & Live Conformance Proof:**
   - Unit tests: `go test -race -count=1 ./...`
   - Integration tests (`-tags=integration`): run against PostgreSQL exporting `CHOREO_TRACE_OUT=artifacts/choreography-trace.json`.
   - Run `choreo verify -spec ./specs -trace ./artifacts/choreography-trace.json`.
3. **PR Choreography & Event Schema Compatibility Check (Pull Requests):**
   - Check out full git history (`fetch-depth: 0`) and run `forge check-events -dir . -against origin/${{ github.base_ref }}` (or `-against .git#branch=main`) to enforce `EVENT001`–`EVENT005` against committed `vN` domain events.
   - Compare PR trace/specs against baseline (`choreo diff -base ... -head ... -md-out ... -html-out ...`) and run `choreo check -diff ... -fail-on-removed-contracts`.
   - Upload `choreography-diff.html`, `choreography-diff.md`, and `choreography-map.html` as workflow artifacts for reviewer inspection.
4. **Security Gate:**
   - `gosec ./...` (or `gosec -exclude-generated ./...` when generated `.pb.go`/OpenAPI code is present).
   - `govulncheck ./...` across modules.

## 2. Version & Pinning Discipline

- Resolve current Go, Node, `golangci-lint`, `actions/checkout`, and `actions/setup-go` versions dynamically when authoring workflows and pin third-party GitHub Actions to **40-character commit SHAs** (with a trailing `# vX.Y.Z` comment).
- Configure `GOTOOLCHAIN: local` matching `go.mod` cleanly.
