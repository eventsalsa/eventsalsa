# `.go-arch-lint.yml` (v3) & `<ctx>/infra/` Layout Reference

## Canonical `<ctx>/infra/` Subpackage Tree

```text
<ctx>/infra/
├── persistence/              # stores, snapshots, eventmap-gen, StateRepository, operational tables (such as *_reservations, *_claims, *_refs), DB codecs (+ crypto/ only if shared)
├── commands/                 # domain command handlers (place_order.go) + shared errors.go (ErrorClassifierMiddleware)
├── public/commands/vN/       # versioned command handlers mirroring <ctx>/public/commands/vN/
├── public/queries/vN/        # versioned query handlers mirroring <ctx>/public/queries/vN/
├── projections/              # lightweight, disposable inline/async read-model projections (order_summaries_v1.go / OrderSummariesV1)
├── reactors/                 # event-store Reactor/TxReactor handlers, relays, and outbound contract publishing (event-sourced only)
├── subscribers/              # inbound broker message handlers (cross-BC Inbound ACLs + intra-BC policies)
├── messaging/                # BC-local subject constants, codecs, outbox forwarders & router wiring; extract shared transport/middleware to platform/messaging/ when shared across BCs
└── gateways/                 # outbound ACL clients for external systems (transports injected via bootstrap)
```

## `.go-arch-lint.yml` (`version: 3`) Template

Adapt component paths to match the repository layout (single-service or monorepo `--project-path <dir>` beside `go.mod`).

```yaml
version: 3
allow: { depOnAnyVendor: false }
excludeFiles: [_test\.go$]

components:
  # Always anchor paths (<ctx>/public/** vs <ctx>/infra/** — never **/public/**)
  # so <ctx>/infra/public/ is never confused with <ctx>/public/.
  ordering/domain: { in: internal/ordering/domain/** }
  ordering/public: { in: internal/ordering/public/** }
  ordering/infra:  { in: internal/ordering/infra/** }
  payments/domain: { in: internal/payments/domain/** }
  payments/public: { in: internal/payments/public/** }
  payments/infra:  { in: internal/payments/infra/** }
  config:          { in: internal/config/** } # omit from deps: when stdlib-only; set { anyVendorDeps: true } when importing an env parser
  platform:        { in: internal/platform/** } # recommended when multiple BCs share technical plumbing (zero business logic)
  shared:          { in: internal/shared/** }
  migrations:      { in: migrations/** }
  delivery:        { in: internal/delivery/** }
  bootstrap:       { in: internal/bootstrap/** }
  entrypoints:     { in: cmd/** }

deps:
  # Zero-dep stdlib components (e.g., shared, migrations) are omitted from deps:
  # because go-arch-lint v3 rejects empty mayDependOn: [] entries.
  ordering/domain: { mayDependOn: [ordering/domain, shared] }
  payments/domain: { mayDependOn: [payments/domain, shared] }
  ordering/public: { anyVendorDeps: true } # tighten with vendors: + canUse: when desired
  payments/public: { anyVendorDeps: true }
  platform:        { mayDependOn: [platform], anyVendorDeps: true }
  ordering/infra:  { mayDependOn: [ordering/infra, ordering/domain, ordering/public, payments/public, platform], anyVendorDeps: true }
  payments/infra:  { mayDependOn: [payments/infra, payments/domain, payments/public, ordering/public, platform], anyVendorDeps: true }
  delivery:        { mayDependOn: [ordering/public, payments/public, platform], anyVendorDeps: true }
  bootstrap:       { mayDependOn: [config, ordering/domain, ordering/public, ordering/infra, payments/domain, payments/public, payments/infra, platform], anyVendorDeps: true }
  entrypoints:     { mayDependOn: [config, bootstrap, delivery, ordering/public, payments/public], anyVendorDeps: true }
```

Run `go-arch-lint check` (or `go-arch-lint check --project-path services/backend` in monorepos).
