# Local Guided PR Review CLI Reference

Copy-pasteable patterns for `eventsalsa-guided-review`. Always prefer plain `git` commands when optional tools are unavailable, and switch to attached GitHub/MCP read tools when running inside a restricted sandbox without local shell, install, or network access.

## 1. Probe Available Tools

```sh
for cmd in git gh delta difft jq gt jj choreo; do
  if command -v "$cmd" >/dev/null 2>&1; then
    printf 'present: %s\n' "$cmd"
  else
    printf 'absent:  %s\n' "$cmd"
  fi
done
```

For `gh-stack`, check `gh extension list 2>/dev/null || true`.

## 2. Non-Destructive Worktree Setup & Cleanup

Fetch the PR head (and base branch) without modifying the active checkout, then open an isolated detached worktree:

```sh
git fetch origin main pull/<PR>/head:refs/remotes/origin/pr/<PR>
git worktree add --detach /tmp/review-pr-<PR> origin/pr/<PR>
```

Inspect files, run tests, or run `choreo` inside `/tmp/review-pr-<PR>`. Remove cleanly when finished:

```sh
git worktree remove /tmp/review-pr-<PR>
git update-ref -d refs/remotes/origin/pr/<PR>
```

## 3. Single-PR Filtered Diffs (Skipping Generated Noise)

Start with an overview before diving into hunks:

```sh
git diff --stat origin/main...origin/pr/<PR>
```

Exclude common generated artifacts and lockfiles (adjust pathspecs to match the repo; check `.gitattributes` `linguist-generated` when present):

```sh
git diff origin/main...origin/pr/<PR> -- . \
  ':(exclude)*.pb.go' \
  ':(exclude)*_gen.go' \
  ':(exclude)zz_generated.*' \
  ':(exclude)go.sum' \
  ':(exclude)package-lock.json' \
  ':(exclude)pnpm-lock.yaml' \
  ':(exclude)yarn.lock'
```

Inspect a focused slice (for example, specs + domain + migrations):

```sh
git diff origin/main...origin/pr/<PR> -- specs/ '**/domain/**' '**/migrations/**'
```

Spot-check whether generated files changed alongside their source definitions (and flag unexpected hand-edits):

```sh
git diff --name-status origin/main...origin/pr/<PR> -- '*.pb.go' '*_gen.go' 'zz_generated.*'
```

## 4. Stacked-PR Discovery, Slices & Re-Reviews

Infer plain GitHub stack topology from `baseRefName -> headRefName` chains:

```sh
gh pr list --state open --limit 50 \
  --json number,title,baseRefName,headRefName,headRefOid,isDraft
```

If `jq` is installed, print a compact table:

```sh
gh pr list --state open --limit 50 \
  --json number,baseRefName,headRefName,title \
  --jq '.[] | "#\(.number)\t\(.baseRefName) <- \(.headRefName)\t\(.title)"'
```

Fetch each stack ref safely, then compare both incremental and cumulative deltas:

```sh
# Incremental slice for one PR in the stack (parent -> child)
git diff origin/<parent-branch>...origin/<child-branch> -- . ':(exclude)*.pb.go' ':(exclude)*_gen.go'

# Cumulative delta across the entire stack (trunk -> tip)
git diff --stat origin/main...origin/<tip-branch>

# Re-review after a rebase or force-push (old base..old tip vs new base..new tip)
git range-diff origin/<old-base>..<old-head-sha> origin/<new-base>..<new-head-sha>
```

If Graphite (`gt`), `gh-stack`, or Jujutsu (`jj`) is already installed, use its read-only stack view (e.g., `gt log short` or `jj log`) to cross-check parent/child order before diffing.

## 5. Choreography Context (When Flows Are Touched)

When a PR changes `.choreo` specs, domain/infra flows, or messaging routes, inspect spec evolution first (see `eventsalsa-pr-workflows` for full base-vs-head trace diffing and PR-description artifacts):

```sh
choreo diff -base <base-specs-dir> -head <head-specs-dir>
```

If live traces exist in temp paths, pass those into `choreo diff` and `choreo check -diff <diff.json>` to highlight added, removed, or changed contracts, policies, ACLs, and external calls before walking through Go files.

If `delta` is installed, `.choreo` files are in the diff, you are not in a restricted sandbox, and `delta --list-languages | grep -qi choreo` finds nothing, mention once that installing `choreo/editors/sublime/choreo.sublime-syntax` via `bat cache --build` enables permanent `.choreo` highlighting in `delta` (see [choreo/editors/sublime/README.md](https://github.com/eventsalsa/eventsalsa/blob/main/choreo/editors/sublime/README.md)). Until then, `-c delta.default-language=proto` gives a quick rough fallback for `.choreo` diffs without affecting `.md` files:

```sh
git -c core.pager=delta -c delta.default-language=proto diff origin/main...origin/pr/<PR> -- specs/
```

## 6. Optional Local Tooling (Graceful Fallback)

| Tool | Role | Plain-`git` Fallback |
| :--- | :--- | :--- |
| `gh` | PR metadata, stack discovery, optional review posting | Attached GitHub/MCP tools or `git fetch` |
| `delta` | Syntax-highlighted side-by-side diffs (`git -c core.pager=delta diff ...`) | `git diff` |
| `difft` (`difftastic`) | Syntax-aware structural diffs (`GIT_EXTERNAL_DIFF=difft git diff ...`) | `git diff --word-diff` |
| `jq` | Compact stack/JSON formatting | `gh --jq` or raw JSON inspection |
| `gt` / `gh-stack` / `jj` | Native stack navigation if already used by the repo | `gh pr list` `baseRefName -> headRefName` chain |

Only suggest installing missing tools in writable interactive environments—never inside restricted sandboxes.

## 7. Optional Confirmed GitHub Review Posting

Never submit comments, request changes, or approve without explicit user confirmation of the exact text and review status:

```sh
# Comment-only review
gh pr review <PR> --comment --body "<confirmed feedback>"

# Request changes
gh pr review <PR> --request-changes --body "<confirmed feedback>"
```

When operating through MCP tools in a sandbox, use the equivalent pending/comment review tools under the same explicit confirmation rule.
