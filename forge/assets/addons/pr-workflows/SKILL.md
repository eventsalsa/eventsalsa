---
name: eventsalsa-pr-workflows
addon: pr-workflows
summary: Fitting eventsalsa choreography diffs, checks, and visual previews into existing PR workflows
description: Fit eventsalsa choreography verification, diffs, and graph screenshots cleanly into standard pull request workflows.
---

# Eventsalsa PR Workflows

Applies when fitting `eventsalsa` choreography checks, diffs, and visual graph previews into a repository's existing pull request workflow.

1. **Augment existing PR workflows cleanly:** Enhance normal feature or bugfix PRs rather than creating separate choreography PRs. Only run choreography diff and preview steps when the PR modifies `.choreo` specs, domain/application flows, or traced integration behavior—skip empty choreography sections on unrelated PRs (docs, dependencies, or build tooling).
2. **Generate diff & gate outside committed source:** Export `CHOREO_TRACE_OUT` across base (`main`) and head integration runs into untracked/temp paths (never generate diffs or HTML inside `*_test.go`), run `choreo diff -base <base.json> -head <head.json> -base-ref main -head-ref <branch> -json-out <dir>/choreography-diff.json -md-out <dir>/choreography-diff.md -html-out <dir>/choreography-diff.html`, and run `choreo check -diff <dir>/choreography-diff.json` (plus `-fail-on-removed-contracts` / `-fail-on-removed-nodes` per repo policy).
3. **Capture & inspect visual graph screenshots:** When traces changed, open `<dir>/choreography-diff.html` in a headless Chromium/Playwright browser (`>= 1440x900`), let Cytoscape/dagre settle (`Fit View`; enable `Touched Only` when helpful on large graphs), capture `<dir>/choreography-diff.png`, and visually inspect the PNG (never attach a blank, pre-layout, or clipped canvas).
4. **Embed inside your PR description without git bloat:** Append a `### Choreography Diff` subsection (`![Choreography Diff](<url>)` hosted on PR screenshot/asset storage plus `choreography-diff.md`) inside your repository's existing PR template or open-PR flow—keeping normal summary, test results, and linked issues intact without committing generated `.png`, `.html`, or diff `.json` dumps unless the repo explicitly tracks baselines.
