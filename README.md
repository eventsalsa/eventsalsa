# eventsalsa

A component-based, PostgreSQL-native stack for event sourcing in Go — hosted at [`eventsalsa.dev`](https://eventsalsa.dev).

## Components

| Component | Import Path | Description |
| :--- | :--- | :--- |
| **Store** | `eventsalsa.dev/store` | Append-only event store, authoritative `stream_heads` optimistic concurrency, range partitioning, SQL migrations, and `eventmap-gen` |
| **Consumer** | `eventsalsa.dev/consumer` | Horizontally scalable async consumer daemon with PostgreSQL MVCC visibility-horizon checkpointing, leader election, and telemetry |
| **Snapshot** | `eventsalsa.dev/snapshot` | Generic (`[T any]`) stream state snapshotting with pluggable codecs, payload transformers, and schema upcasters |
| **Encryption** | `eventsalsa.dev/encryption` | KMS-native envelope encryption (`kek/local`, `kek/awskms`, `kek/gcpkms`), AAD scope binding, GDPR crypto-shredding, and blind indexing |
| **CQRS** | `eventsalsa.dev/cqrs` | Transport-free `cqrs/command` (`Bus.Dispatch`), `cqrs/query` (`Execute`), observability middleware, and jittered retries (`0.0.x` pre-release) |
| **Spectest** | `eventsalsa.dev/spectest` | Zero-dependency `Given / When / Then` BDD test harness for pure `initial`, `evolve`, and `decide` domain functions (`0.0.x` pre-release) |
| **Choreo** | `eventsalsa.dev/choreo` | Interactive Event Storming choreography graphs, `diff` PR summaries & contract gates, and non-intrusive `choreo/trace` test decorators (`0.0.x` pre-release) |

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

# Optional Cloud KMS providers (isolated Go sub-modules)
go get eventsalsa.dev/encryption/kek/awskms
go get eventsalsa.dev/encryption/kek/gcpkms
```

Requires Go `1.27.4+`. PostgreSQL (`pgx/v5`) is required for `store`, `consumer`, `snapshot`, and `encryption`; `eventsalsa.dev/cqrs`, `eventsalsa.dev/spectest`, and core `eventsalsa.dev/choreo` have zero database dependencies.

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
├── choreo/                 # Module: eventsalsa.dev/choreo (+ cmd/choreo, diff, viewer)
│   ├── trace/              # Module: eventsalsa.dev/choreo/trace (test wrappers)
│   └── examples/           # Non-published runnable Ordering <-> Payments example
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
```

## License

Licensed under the Apache License, Version 2.0. See [LICENSE](LICENSE).
