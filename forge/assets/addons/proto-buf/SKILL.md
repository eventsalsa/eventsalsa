---
name: eventsalsa-proto-buf
addon: proto-buf
summary: Protobuf public contracts (protos/, buf lint, *pb pointers, timestamppb guards, gosec -exclude-generated)
description: Contract-first Protobuf integration events, commands, and queries via protoc/buf with pointer safety and Eventsalsa boundaries.
---

# Optional Add-On: Protobuf Public Contracts (`proto-buf`)

Use Protobuf schemas when publishing typed cross-module contracts or strongly typed public CQRS command/query DTOs while keeping `internal/<module>/domain/` completely free of `protobuf` imports (`FORGE001`).

## 1. Layout & Generation

```text
service/
├── buf.yaml
├── generate.go
└── protos/<module>/
    ├── commands/<command>.proto      # One public command contract per file
    ├── events/<event>.proto          # One outbound integration event contract per file
    └── queries/<query>.proto         # One query request or response DTO per file
```

- Generate `*.pb.go` into `internal/<module>/public/{commands,events,queries}/` alongside small focused `topics.go` (contract topic constants) and `status.go` (read-model status constants / sentinel query errors).
- Configure `buf.yaml` (`STANDARD` lint rules): either place `.proto` files under versioned directories (`protos/<module>/<kind>/v1/*.proto`) or set `except: [PACKAGE_DIRECTORY_MATCH]` when using flat `protos/<module>/<kind>/*.proto`.
- Resolve `google.golang.org/protobuf`, `protoc-gen-go`, and `buf` from the repository's live Go/CLI toolchain rather than pinning tool versions in static templates.

## 2. Hard Safety & Interop Rules

1. **Always pass generated protobuf structs by pointer (`*pb.Msg`)**:
   - Generated structs embed `protoimpl.MessageState` (atomic/mutex internals). Passing by value triggers `go vet` `copylocks` errors across `command.Bus`, `query.Bus`, `http/`, and slices in tests.
   - Always serialize and deserialize Watermill integration messages via `proto.Marshal` / `proto.Unmarshal`.
2. **Guard `timestamppb.Timestamp` against `nil`**:
   - `(*timestamppb.Timestamp)(nil).AsTime()` returns `1970-01-01T00:00:00Z`, not `time.Time{}`.
   - Always check `if ts != nil && ts.IsValid() { t = ts.AsTime() }` in every CQRS handler and inbound subscriber adapter.
3. **JSON HTTP Responses for Proto Queries**:
   - Marshal protobuf query DTOs returned over REST using `protojson.MarshalOptions{UseProtoNames: true, EmitUnpopulated: true}` so `google.protobuf.Timestamp` renders as RFC3339 rather than `{seconds, nanos}` and zero-valued fields are preserved.
4. **Integer Range & Static Security Scans**:
   - Validate integer bounds cleanly (`int` -> `int32`) in outbound mappers so `gosec` (`G115`) passes without `#nosec`.
   - Pass `-exclude-generated` (`gosec -exclude-generated ./...`) when scanning repositories containing `protoc-gen-go` `*.pb.go` files (which contain generated `unsafe.Slice` helpers).
5. **Self-Contained Event-First Contracts & Compatibility**:
   - Derive every outbound integration contract field directly from the emitting module's settled domain `event` payload (`PersistedEvent` -> `Encode*`); evolve domain `v(N+1)` + upcasting rather than looking up auxiliary SQL tables in relays.
   - Run both `buf lint` / `buf breaking` on `protos/` and `choreo check -fail-on-removed-contracts` on live choreography diffs.
