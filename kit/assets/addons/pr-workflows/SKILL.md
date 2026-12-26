---
name: eventsalsa-pr-workflows
addon: pr-workflows
summary: Integrate choreography diffs, checks, and visual previews cleanly into PR workflows
description: Fit eventsalsa choreography verification, diffs, and graph screenshots cleanly into standard pull request workflows without git bloat.
---

# Eventsalsa PR Workflows (`pr-workflows`)

Pull-request review integration for repositories using `.choreo` specs and live trace diffs.

1. **Selective choreography sections:** Include choreography diff and preview details inside the PR description only when the PR modifies `.choreo` specs, domain/infra flows, messaging routes, or traced integration behavior—omit empty sections on unrelated PRs.
2. **Two-step diff & gate as CI/temp artifacts:** Export `CHOREO_TRACE_OUT` for base and head integration runs into untracked/temp paths, generate diff artifacts (`choreo diff -base <base> -head <head> -json-out ... -md-out ... -html-out ...`), and enforce `choreo check -diff <diff.json>` per repo policy.
3. **Visual verification before embedding:** Render and visually inspect the diff graph (via headless browser at desktop resolution after layout settles) so reviewers never receive a blank, unlaid-out, or clipped canvas.
4. **Zero git bloat:** Embed the Markdown summary and hosted screenshot inside the PR description while keeping generated HTML, PNG, and diff JSON outputs untracked unless baselines are explicitly committed.
