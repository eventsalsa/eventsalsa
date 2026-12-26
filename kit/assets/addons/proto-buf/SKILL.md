---
name: eventsalsa-proto-buf
addon: proto-buf
summary: Protobuf public contracts, *pb pointer discipline, timestamppb guards, protojson, and gosec flags
description: Wire Protobuf public contracts safely across commands, queries, HTTP/protojson, and Watermill integration events.
---

# Protobuf Public Contracts

Applies when `proto-buf` is active: define all public contracts (`commands`, `queries`, `events`) in `.proto` under `contracts/protos/<ctx>/{commands,queries,events}/v1/` and generate Go stubs into `<ctx>/public/{commands,queries,events}/v1/` (no accidental Go/Proto hybrid; use vanilla Go structs across all three only when `proto-buf` is not active), keeping internal policy-only commands out of `public/commands/` and reserving `topics.go` (`public/topics.go` or `public/events/vN/topics.go`) strictly for published cross-BC integration contract topics (internal command and DLQ topics stay in `<ctx>/infra/messaging/`). Rely on `.proto` package versioning (`.v1`, `.v2`) and omit redundant `V1`/`V2` suffixes from Protobuf message names. Keep `public/errors.go` as a compact BC Go error contract translated in `<ctx>/infra/cqrs` via `command.ErrorClassifierMiddleware`, preferring coarse public boundary sentinels over 1:1 clones of every internal domain error.

1. **Pointer discipline (`copylocks`):** Always register and pass generated `*.pb.go` messages by pointer (`*pb.Msg`) across `command.Bus`, `query.Bus`, transport handlers, and Watermill (`proto.Marshal`/`proto.Unmarshal`) so `protoimpl.MessageState` locks are never copied.
2. **Timestamp & numeric bounds:** Guard `(*timestamppb.Timestamp)(nil).AsTime()` (returns Unix epoch rather than zero `time.Time{}`) with `if ts != nil && ts.IsValid()`. Bounds-check integer conversions (`int` -> `int32`) in outbound mappers so `gosec` (`G115`) stays clean.
3. **REST JSON & security scanning:** Marshal Protobuf query DTOs over HTTP with `protojson.MarshalOptions{UseProtoNames: true, EmitUnpopulated: true}` so timestamps render RFC3339 and zero fields are preserved. Run `gosec -exclude-generated ./...` when `*.pb.go` generated `unsafe.Slice` helpers are present.
4. **Reproducible codegen, compatibility & event parity:** Anchor `*.pb.go` generation in committed `//go:generate` directives placed where the schema toolchain resolves config cleanly—either at the module root for `buf generate` / multi-context `protoc` runs or inside each `<ctx>/public` package—so `go generate ./...` regenerates stubs directly from `.proto` schemas without manual CLI steps. Prefer a portable `buf generate` plugin configuration using `local: ["go", "-C", "<module-dir>", "tool", "protoc-gen-go"]` (avoiding wrapper scripts with hardcoded `-I /usr/include`). When invoking `protoc` across bounded contexts, pass `-I .../contracts/protos` with relative `<ctx>/{commands,queries,events}/v1/*.proto` paths rather than `-I .../<ctx>/v1 *.proto` to avoid runtime `protoregistry` filename collisions across bounded contexts. Run `buf lint` / `buf breaking` on `.proto` schemas (separate `.proto` packages under `contracts/protos/<ctx>/{commands,queries,events}/v1/` avoid `buf lint` `PACKAGE_SAME_GO_PACKAGE` collisions when generating into `<ctx>/public/{commands,queries,events}/v1/`), and populate outbound integration contracts directly from settled module events (evolving domain `v(N+1)` when new fields belong to that module).

## Pinning Codegen Tools (`go.mod`)

For reproducible, offline-safe `go generate ./...` runs, pin `buf` and `protoc-gen-go` via Go 1.27 `tool` directives in the module's `go.mod` (matching the `go tool` convention in `eventsalsa-openapi-ogen`; add these explicitly, as `eventsalsa init` does not scaffold a `buf` tool entry):

```go
tool (
	github.com/bufbuild/buf/cmd/buf
	google.golang.org/protobuf/cmd/protoc-gen-go
)
```

Invoke the pinned toolchain with `//go:generate go tool buf generate` (pairing with `local: ["go", "-C", "<module-dir>", "tool", "protoc-gen-go"]` in the Buf generator config).
