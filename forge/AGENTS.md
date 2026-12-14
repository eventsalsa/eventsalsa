# Agent Guidelines — `eventsalsa/forge`

- `eventsalsa.dev/forge` must remain **100% pure Go standard library** (zero third-party dependencies in `forge/go.mod`).
- Never overwrite user content outside `<!-- eventsalsa-forge:begin -->` / `<!-- eventsalsa-forge:end -->` in shared files (`AGENTS.md`, `CLAUDE.md`, `.rules`).
- Never introduce "bounded context" meta-terminology in application `domain/` or `infra/` Go examples inside embedded skills.
- Keep embedded `eventsalsa.md` (`<= 55` lines) and all skills/add-ons (`<= 40` lines) concise and free of banned identifiers in `kit_test.go`; keep `fx` opt-in via `-addons fx` (outside `AllPacks()`).
- Keep `eventcheck` discovery (`auto` = union of `eventmap-gen` and `**/domain/events`, falling back to non-`public` `**/events` only when both are empty; `eventmap-gen` = strictly sniffed targets with zero fallback) identical across disk (`discover.go`) and Git baselines (`git.go`).
