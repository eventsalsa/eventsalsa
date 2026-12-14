# Agent Guidelines — `eventsalsa/forge`

- `eventsalsa.dev/forge` must remain **100% pure Go standard library** (zero third-party dependencies in `forge/go.mod`).
- Never overwrite user content outside `<!-- eventsalsa-forge:begin -->` / `<!-- eventsalsa-forge:end -->` in shared files (`AGENTS.md`, `CLAUDE.md`, `.rules`).
- Never introduce "bounded context" meta-terminology in application `domain/` or `infra/` Go examples inside embedded skills.
