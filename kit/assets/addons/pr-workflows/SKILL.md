---
name: eventsalsa-pr-workflows
addon: pr-workflows
summary: Fitting eventsalsa choreography diffs, checks, and visual previews into existing PR workflows
description: Fit eventsalsa choreography verification, diffs, and graph screenshots cleanly into standard pull request workflows.
---

# Eventsalsa PR Workflows

Applies when fitting `eventsalsa` choreography checks, diffs, and visual graph previews into a repository's pull request workflow.

1. **Augment feature and bugfix PRs selectively:** Include choreography diff and preview sections directly inside your normal PR description whenever the PR modifies `.choreo` specs, domain/infra flows, messaging routes, or traced integration behavior—skip empty choreography sections on unrelated PRs (docs, dependencies, or build tooling).
2. **Generate diff & gate as CLI/CI artifacts:** Export `CHOREO_TRACE_OUT` across base (e.g., `main`) and head integration runs into untracked/temp paths, run `choreo diff -base <base.json> -head <head.json> -base-ref <base> -head-ref <branch> -json-out <dir>/choreography-diff.json -md-out <dir>/choreography-diff.md -html-out <dir>/choreography-diff.html`, and run `choreo check -diff <dir>/choreography-diff.json` (with `-fail-on-removed-contracts` / `-fail-on-removed-nodes` per repo policy).
3. **Capture & inspect visual graph screenshots:** When traces change, open `<dir>/choreography-diff.html` in a headless Chromium/Playwright browser (`>= 1440x900`), let Cytoscape/dagre settle (`Fit View`; toggle `Touched Only` as needed), capture `<dir>/choreography-diff.png`, and visually inspect the PNG so the PR never receives a blank, pre-layout, or clipped canvas.
4. **Embed inside the PR description without git bloat:** Append a `### Choreography Diff` subsection (`![Choreography Diff](<url>)` hosted on PR screenshot/asset storage plus `choreography-diff.md`) inside your PR summary while leaving generated `.png`, `.html`, and diff `.json` outputs untracked unless baselines are explicitly committed.
