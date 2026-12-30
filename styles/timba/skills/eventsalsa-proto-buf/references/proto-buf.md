# Protobuf & Buf Configuration Reference

## `go.mod` Tool Pins

Pin strictly stable releases (no `-rc`, `-alpha`, or `-beta`, including transitive deps):

```go
tool (
	github.com/bufbuild/buf/cmd/buf
	google.golang.org/protobuf/cmd/protoc-gen-go
)
```

## `contracts/protos/buf.yaml` & `buf.gen.yaml`

```yaml
# contracts/protos/buf.yaml
version: v2
lint:
  use:
    - STANDARD
breaking:
  use:
    - FILE
```

```yaml
# contracts/protos/buf.gen.yaml
version: v2
plugins:
  - local: ["go", "-C", "../../services/backend", "tool", "protoc-gen-go"]
    out: ../../services/backend
    opt:
      - module=<your-go-module-path>
```

Set each `.proto` file's `option go_package` to `<your-go-module-path>/internal/<ctx>/public/{commands,queries,events}/v1;<pkg>` so stubs land cleanly under `<ctx>/public/{commands,queries,events}/v1/` (adjust `-C` and `out` for single-service layouts). Separate `.proto` packages per `<ctx>/{commands,queries,events}/v1/` avoid `PACKAGE_SAME_GO_PACKAGE` collisions and runtime `protoregistry` filename clashes. When invoking `protoc` directly across contexts, pass `-I .../contracts/protos` with relative `<ctx>/{commands,queries,events}/v1/*.proto` paths.

Anchor generation with `//go:generate go tool buf generate ../../contracts/protos` inside a package belonging to the Go module where `buf` is pinned (or `//go:generate go tool buf generate` when `buf.yaml` sits alongside `go.mod`) so `go generate ./...` regenerates stubs cleanly.

## Boundary Idioms

- **Timestamps:** Guard `ts != nil && ts.IsValid()` before calling `ts.AsTime()` (`nil` yields Unix epoch instead of zero `time.Time{}`).
- **REST JSON:** Use `protojson.MarshalOptions{UseProtoNames: true, EmitUnpopulated: true}` when serializing Protobuf DTOs over HTTP.
- **Security scan:** Invoke `gosec -exclude-generated ./...` when `*.pb.go` files are present, and bounds-check narrowing integer conversions (`int` → `int32`).
