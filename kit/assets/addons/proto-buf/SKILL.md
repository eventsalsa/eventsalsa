---
name: eventsalsa-proto-buf
addon: proto-buf
summary: Protobuf public contracts, package versioning, reproducible buf codegen, and safe boundary decoding
description: Interpret versioned public commands, queries, and integration events as Protobuf contracts generated reproducibly with Buf.
---

# Protobuf Public Contracts (`proto-buf`)

Contract interpretation when `proto-buf` is enabled.

1. **All-Protobuf public surface:** Define all three public contract categories (`commands`, `queries`, `events`) in `.proto` under `contracts/protos/<ctx>/{commands,queries,events}/v1/` and generate Go stubs into `<ctx>/public/{commands,queries,events}/v1/` (no accidental Go/Proto hybrid). Rely on `.proto` package versioning (`.v1`, `.v2`) without redundant `V1`/`V2` suffixes on message names. Keep internal policy-only commands out of `public/commands/`, compact boundary sentinels in `public/errors.go`, and `topics.go` scoped strictly to cross-BC integration contract topics (per `eventsalsa-cqrs`).
2. **Safe contract handling:** Pass generated messages by pointer (`*pb.Msg`) across buses, handlers, and brokers so protobuf runtime state is never copied. Validate optional timestamps/numbers at boundary mappers, populate outbound integration contracts from settled module events, and keep `gosec` scanning clean over hand-written code.
3. **Reproducible, breaking-checked codegen:** Pin `buf` and `protoc-gen-go` via `go.mod` `tool` directives (stable releases only) and anchor generation in committed `//go:generate` directives with portable relative plugin paths (never hardcoded machine paths). Run `buf lint` and `buf breaking` in CI and local checks.
4. **Reference config:** Read [`references/proto-buf.md`](references/proto-buf.md) for verified `buf.yaml`, `buf.gen.yaml`, `go.mod` tool pins, and boundary helper idioms.
