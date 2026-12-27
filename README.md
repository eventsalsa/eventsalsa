# eventsalsa

A modular, PostgreSQL-native Go stack for spec-driven DDD, CQRS, and Event Sourcing, hosted at [`eventsalsa.dev`](https://eventsalsa.dev).

> [!WARNING]
> **Pre-`1.0.0` Software — Breaking Changes Expected:** All `eventsalsa` components are currently on pre-`1.0.0` (`0.x` / `0.0.x`) release series. Public APIs, schemas, CLI flags, configuration formats, and runtime behavior may introduce breaking changes with **no backwards-compatibility guarantees** until each component reaches `1.0.0`. Components on `0.x` (`0.1+`, such as `store`, `consumer`, and `encryption`) maintain a per-component `UPGRADING.md` guide; `0.0.x` components do not. Pin exact module and tool versions and review release notes (and `UPGRADING.md` where applicable) before upgrading.

## Components

| Component | Import Path | Description |
| :--- | :--- | :--- |
| **Store** | `eventsalsa.dev/store` | Append-only event store, authoritative `stream_heads` optimistic concurrency, range partitioning, SQL migrations, and `eventmap-gen` |
| **Consumer** | `eventsalsa.dev/consumer` | Horizontally scalable async consumer daemon with PostgreSQL MVCC visibility-horizon checkpointing, leader election, and telemetry |
| **Snapshot** | `eventsalsa.dev/snapshot` | Generic (`[T any]`) stream state snapshotting with pluggable codecs, payload transformers, and schema upcasters |
| **Encryption** | `eventsalsa.dev/encryption` | KMS-native envelope encryption (`kek/local`, `kek/awskms`, `kek/gcpkms`), AAD scope binding, GDPR crypto-shredding, and blind indexing |
| **CQRS** | `eventsalsa.dev/cqrs` | Transport-free `cqrs/command` (`Bus.Dispatch`), `cqrs/query` (`Execute`), observability middleware, and jittered retries (`0.0.x` pre-release) |
| **Spectest** | `eventsalsa.dev/spectest` | Zero-dependency `Given / When / Then` BDD test harness for pure `initial`, `evolve`, and `decide` domain functions (`0.0.x` pre-release) |
| **Choreo** | `eventsalsa.dev/choreo` | Interactive Event Storming choreography graphs, `.choreo` spec DSL/linter/LSP, `diff` PR summaries & contract gates, and `choreo/trace` test decorators (`0.0.x` pre-release) |
| **Kit** | `eventsalsa.dev/kit` | Official Eventsalsa rules & skills kit for Zed, Antigravity, Claude Code, Cursor, and `AGENTS.md`, plus domain event schema & spec checks (`eventsalsa check-events`) |

## Installation

```bash
go get eventsalsa.dev/store
go get eventsalsa.dev/consumer
go get eventsalsa.dev/snapshot
go get eventsalsa.dev/encryption
go get eventsalsa.dev/cqrs
go get eventsalsa.dev/spectest
go get eventsalsa.dev/choreo
go get eventsalsa.dev/choreo/trace
go get eventsalsa.dev/kit

# CLI tools for choreography verification and rules/skills scaffolding
go install eventsalsa.dev/choreo/cmd/choreo@latest
go install eventsalsa.dev/kit/cmd/eventsalsa@latest
# Prebuilt binaries and Debian packages (.tar.gz, .zip, .deb + checksums.txt)
# are also published on GitHub Releases under choreo/v* and kit/v* tags:
# https://github.com/eventsalsa/eventsalsa/releases

# Optional Cloud KMS providers (isolated Go sub-modules)
go get eventsalsa.dev/encryption/kek/awskms
go get eventsalsa.dev/encryption/kek/gcpkms
```

Requires Go `1.27.4+`. PostgreSQL (`pgx/v5`) is required for `store`, `consumer`, `snapshot`, and `encryption`; `eventsalsa.dev/cqrs`, `eventsalsa.dev/spectest`, core `eventsalsa.dev/choreo`, and `eventsalsa.dev/kit` have zero database dependencies.

## Documentation

Full guides, component reference, and architectural documentation live at **[https://eventsalsa.dev](https://eventsalsa.dev)** (source in [`docs/`](./docs/)).

## Repository Layout

```text
eventsalsa/
├── store/                  # Module: eventsalsa.dev/store
├── snapshot/               # Module: eventsalsa.dev/snapshot
├── consumer/               # Module: eventsalsa.dev/consumer
├── encryption/             # Module: eventsalsa.dev/encryption
│   ├── kek/awskms/         # Module: eventsalsa.dev/encryption/kek/awskms
│   ├── kek/gcpkms/         # Module: eventsalsa.dev/encryption/kek/gcpkms
│   └── examples/           # Non-published runnable examples
├── cqrs/                   # Module: eventsalsa.dev/cqrs
│   ├── persistence/        # Module: eventsalsa.dev/cqrs/persistence
│   │   └── postgres/       # Module: eventsalsa.dev/cqrs/persistence/postgres
│   └── examples/           # Non-published runnable examples
├── spectest/               # Module: eventsalsa.dev/spectest
├── choreo/                 # Module: eventsalsa.dev/choreo (+ cmd/choreo, spec, lint, lsp, diff, viewer, editors)
│   ├── trace/              # Module: eventsalsa.dev/choreo/trace (test wrappers)
│   └── examples/           # Non-published runnable Ordering <-> Payments example
├── kit/                    # Module: eventsalsa.dev/kit (+ eventcheck, cmd/eventsalsa, embedded rules & skills kit)
└── docs/                   # Astro + Starlight website & Go vanity endpoint
```

## Development

```bash
# Run full suite across all Go modules and docs (requires Docker for testcontainers)
make check

# Run per-module checks
make check-store
make check-snapshot
make check-consumer
make check-encryption
make check-cqrs
make check-spectest
make check-choreo
make check-kit
```

## License

Licensed under the Apache License, Version 2.0. See [LICENSE](LICENSE).
