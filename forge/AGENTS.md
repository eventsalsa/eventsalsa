# Agent Guidelines — `eventsalsa/forge`

- `eventsalsa.dev/forge` must remain **100% pure Go standard library** (zero third-party dependencies in `forge/go.mod`).
- `AGENTS.md` and `.agents/skills/` are the mandatory baseline; never overwrite user content outside `<!-- eventsalsa-forge:begin -->` / `<!-- eventsalsa-forge:end -->` in `AGENTS.md` or custom user skills, and preserve custom `CLAUDE.md` / `.claude/skills/` files safely.
- Write all `forge/assets/` markdown files for cold-start independent coding agents: keep tactical domain/choreo semantics clearly separated from runtime Go implementation interpretations, free of conversational artifacts, historical migration notes, or arbitrary line caps. Keep `fx`, `pr-workflows`, and `storming` opt-in (outside `AllPacks()`).
- Keep `eventcheck` discovery (`auto` = union of `eventmap-gen` and `**/domain/events`, falling back to non-`public` `**/events` only when both are empty; `eventmap-gen` = strictly sniffed targets with zero fallback) identical across disk (`discover.go`) and Git baselines (`git.go`).
