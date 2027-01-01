---
name: eventsalsa-proto-buf
summary: Protobuf public contracts, package versioning, reproducible buf codegen, and safe boundary decoding
description: Interpret versioned public commands, queries, and integration events as Protobuf contracts generated reproducibly with Buf.
---

# Protobuf Public Contracts (`eventsalsa-proto-buf`)

Contract interpretation for Protobuf public contracts under the `timba` style.

1. **All-Protobuf public surface:** Define all three public contract categories (`commands`, `queries`, `events`) in `.proto` under `contracts/protos/<ctx>/{commands,queries,events}/v1/` and generate Go stubs into `<ctx>/public/{commands,queries,events}/v1/` (no accidental Go/Proto hybrid). Rely on `.proto` package versioning (`.v1`, `.v2`) without redundant `V1`/`V2` suffixes on message names. Follow `eventsalsa-cqrs` §3 for policy-only command exclusion, `public/errors.go`, and `topics.go` hygiene.
2. **Safe contract handling:** Pass generated messages by pointer (`*pb.Msg`) across buses, handlers, and brokers so protobuf runtime state is never copied. Validate optional timestamps/numbers at boundary mappers, populate outbound integration contracts from settled module events, and keep `gosec` scanning clean over hand-written code.
3. **Wire confidentiality (`@encrypt`):** Never expose plaintext `@encrypt(erasable|rotatable)` fields in any `public/` `.proto` contract (`commands`, `queries`, `events`), regardless of sync vs. broker transport (`<ctx>/domain` stays plaintext). Follow `eventsalsa-encryption` §3 for `SealedPayload` framing, grouping/splitting, AAD verification, and retained-copy erasure rules.
4. **Reproducible, breaking-checked codegen:** Pin `buf` and `protoc-gen-go` via `go.mod` `tool` directives (stable releases only) and anchor generation in committed `//go:generate` directives with portable relative plugin paths (never hardcoded machine paths). Run `buf lint` and `buf breaking` in CI and local checks.
5. **Reference config:** Read [`references/proto-buf.md`](references/proto-buf.md) for verified `buf.yaml`, `buf.gen.yaml`, `go.mod` tool pins, and boundary helper idioms.
