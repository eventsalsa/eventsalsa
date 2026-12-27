---
name: eventsalsa-github-ci
addon: github-ci
summary: Least-privilege GitHub Actions CI & security gates (fmt, lint, arch, specs, events, choreo, SHA pinning)
description: Configure least-privilege GitHub Actions workflows automating lint, tests, architecture/spec/event gates, security scans, and single-workflow releases.
---

# GitHub Actions CI & Security Workflows (`github-ci`)

CI/CD interpretation enforcing every verification gate with least privilege and supply-chain hygiene.

1. **Core CI gates:** Use the Go toolchain matching `go.mod` (`GOTOOLCHAIN: local`) and run formatting (`gofmt -l .`), `go vet ./...`, `golangci-lint`, `go test -race -count=1 ./...` (plus integration suites when configured), and `go-arch-lint check`. Keep local and CI lint/vet build-tag scope identical (via shared linter config or a shared task-runner target) so integration-tagged suites are never silently skipped in either environment.
2. **Codegen, contract, spec & choreography PR gates:** Fail if `go generate ./...` (when generators are installed) introduces dirty or untracked files. On PRs with full git history (`fetch-depth: 0`), run `buf lint`/`buf breaking` (pointing to the repo-root `.git` relatively when run from a subdirectory), `eventsalsa check-specs -dir .`, `eventsalsa check-events -dir . -against <base>`, `choreo lint -strict -base <base-specs>`, `choreo verify -spec <specs> -trace <trace>` (only when a live trace artifact is generated), and the two-step `choreo diff` → `choreo check -diff` gate for enabled tools.
3. **Security & supply-chain pinning:** Run `gosec` (`-exclude-generated` when generated protobufs exist) and `govulncheck ./...` under read-only default permissions (`contents: read`). Pin every third-party GitHub Action to a live-resolved **40-character commit SHA** (never floating tags or guessed SHAs). Keep any justified static-analysis suppressions narrow and line-scoped with a rationale—never disable rules globally.
4. **Monorepo & automated releases:** Scope Go builds, lint, tests, architecture checks, event compatibility, and security scans to each module root alongside repo-root `eventsalsa check-specs`. When automating releases with `GITHUB_TOKEN`, keep release creation and downstream artifact/container publish jobs inside **one unified workflow** (separate `on: release` workflows do not fire from default-token releases) and restrict write permissions strictly to that release workflow.
