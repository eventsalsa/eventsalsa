---
name: eventsalsa-guided-review
addon: guided-review
summary: Local AI-assisted pull-request review walkthroughs for single and stacked PRs with noise filtering and choreography context
description: Guide reviewers locally through single PRs and stacked PR chains using non-destructive worktrees, filtered diffs, choreography context, sandbox-aware MCP fallbacks, and optional confirmed review posting.
---

# Guided Local PR Review (`guided-review`)

Reviewer-side playbook for navigating high-volume single PRs and stacked PR chains interactively without drowning in web-UI diffs. Complements `eventsalsa-pr-workflows` (which owns author/CI PR-description artifacts).

## 1. Environment & Sandbox Adaptation

- **Probe before assuming:** Check which local tools are already installed (`git`, `gh`, optional diff viewers such as `delta`/`difft`, JSON helpers like `jq`, stack CLIs such as `gt`/`gh-stack`/`jj`, and `choreo`). Outside restricted sandboxes, when `delta` is installed and `.choreo` files appear in the diff, optionally check `delta --list-languages` once and share the `choreo.sublime-syntax` setup note from `references/cli-review.md` if `Choreo` is missing.
- **Optional install suggestions only:** Outside restricted sandboxes, you may briefly suggest helpful optional tools if missing—never require installations or stall a review waiting for them; plain `git` commands always work as the baseline.
- **Sandbox / MCP fallback:** In restricted sandboxes where local installs, shells, or remote `git fetch` are unavailable, recognize the constraint immediately and conduct the guided review using attached GitHub/MCP read tools instead (fetching PR metadata, file lists, diffs, and referenced files).

## 2. Non-Destructive Local Setup

- **Protect the active working tree:** Never overwrite uncommitted edits, auto-stash, or switch branches destructively inside the user's current checkout.
- **Prefer `git worktree` first:** When inspecting PRs locally—especially when running `choreo diff`, tests, or inspecting multiple PRs in a stack—create an isolated temporary `git worktree` and remove it when the review finishes. For quick read-only inspection, `git fetch` + `git diff <base>...<head>` is also safe.

## 3. Single PRs & Stacked PRs

- **Single PR:** Anchor every command against the PR's exact base branch/SHA and filter out mechanical noise so the reviewer focuses on real behavioral changes.
- **Stacked PRs:** Discover the stack topology dynamically—defaulting to inferring the `baseRefName → headRefName` chain via `gh pr list` (or honoring `gt`, `gh-stack`, or `jj` if already in use). Present both each PR's **incremental delta** (`<parent>...<child>`) and the **cumulative stack context** (`<trunk>...<tip>`), and use `git range-diff` on re-reviews after rebases or force-pushes.

## 4. Pragmatic Review Heuristics (Ideas, Not Laws)

Adapt reading order and depth to the change's actual risk instead of enforcing a rigid checklist. Common industry-proven starting points:

- **Intent before mechanics:** Start with `specs/` (`.choreo`, `domain.md`, `infra.md`), public contracts, or PR goals before implementation plumbing.
- **Risk and boundaries early:** Surface trust boundaries, auth/crypto changes, schema migrations, concurrency/retry logic, and failure paths before straightforward wiring.
- **Tests beside behavior:** Pair domain/flow tests with the behavior they verify rather than reviewing all tests blindly at the end.
- **Filter generated churn, verify integrity:** Exclude generated files and lockfiles from human reading diffs while still noting whether they changed, flagging unexpected hand-edits inside generated code, and confirming generators remain clean when relevant.
- **Choreography context first when touched:** On PRs modifying `.choreo` specs, domain/infra flows, or messaging routes, summarize `choreo diff` and `choreo check` output early so the reviewer sees added, removed, or altered flows before opening Go files.

## 5. Interactive Pacing & Optional GitHub Posting

- **One slice at a time:** Guide the reviewer interactively through one PR or cohesive risk slice per turn—supplying copy-pasteable commands, concise focus points (invariants, edge cases, failure modes), and waiting for questions or sign-off before jumping ahead.
- **Read-only by default; ask before posting:** Do not push to submit GitHub reviews automatically—especially on self-reviews. When reviewing someone else's PR (or at wrap-up), you may *ask* whether the user wants findings posted to GitHub. Post **only** after explicit confirmation of the exact comment text and review status (`COMMENT` or `REQUEST_CHANGES`; never auto-approve).
- **Command reference:** Read [`references/cli-review.md`](references/cli-review.md) for copy-pasteable `git worktree`, filtered `git diff`, `git range-diff`, stack discovery, and optional CLI tool patterns.
