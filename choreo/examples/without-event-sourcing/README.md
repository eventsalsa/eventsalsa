# Without Event Sourcing: State-Based Invoicing, External ACLs, Guards, Encryption & Noop

This example demonstrates state-based choreography tracing (`eventsalsa.dev/choreo/trace`) alongside newer `.choreo` DSL constructs and strict Clean Architecture boundaries—with zero `eventsalsa.dev/choreo` imports in `internal/`, `bootstrap/`, or `cmd/app/`.

## What It Demonstrates

- **State-based tracing (`trace.WrapStateAdapter`, `trace.StateEventContext`, `trace.RunPolicy`)**: Wraps the PostgreSQL state repository adapter (`invoicing.invoices`), encrypted SQL outbox (`invoicing.outbox_events`), and inline summary projection (`invoicing.invoice_summaries`) strictly in [`integration_test/`](./integration_test/). Pre-minted event `TraceState` is read inside the outbox decorator via `trace.StateEventContext`, committed executions flush event and inline projection spans atomically, failed or rolled-back executions discard them (`TestRollbackDiscardsStateAdapterSpans`), and post-commit policy reactions rehydrate via `trace.RunPolicy`.
- **External systems & ACL boundaries**:
  - Outbound-only `external EmailNotifier` and bidirectional `external PaymentGateway` (`dispatches RecordSettlement via "PaymentGateway Inbound ACL"`).
  - Real production HTTP adapters in [`internal/invoicing/infra/gateways/`](./internal/invoicing/infra/gateways/) and HMAC-SHA256 webhook verification in [`internal/delivery/http/webhook.go`](./internal/delivery/http/webhook.go), wrapped strictly in tests with `trace.RunExternalCall` / `trace.RunInboundExternal` against local `httptest.Server` stubs.
  - Outbound gateway failure scenario (`invoicing.PaymentGateway -> rejected`).
- **Policy `when` guards**: `BillingPolicy` always calls `PaymentGateway` on `InvoiceSent` and additionally evaluates `when "high value invoice"` (`total_cents >= 100000`) to call `EmailNotifier`.
- **Field-level encryption (`@encrypt(erasable | rotatable)`)**: `InvoiceIssued` v1 encrypts `customer_email` with an erasable per-invoice key and `tax_id` with a rotatable per-customer key using `store/cmd/eventmap-gen -custom` and real `eventsalsa.dev/encryption/kek/local` + `envelope`.
- **Idempotent `-> noop` scenarios**: Voiding an already-voided invoice emits zero events and verifies against `step invoicing.VoidInvoice by Accountant -> noop`.

## Running

From `choreo/examples`:

```bash
# Unit tests (domain spectest, encryption roundtrip/crypto-shredding, HTTP auth/webhook, isolation boundaries)
go test -race -count=1 ./without-event-sourcing/...

# Integration tests (PostgreSQL 17 via Docker + local httptest.Server external stubs)
go test -p 1 -v -race -count=1 -tags=integration ./without-event-sourcing/integration_test

# Export trace snapshot and render HTML map
CHOREO_TRACE_OUT="$PWD/without-event-sourcing/artifacts/choreography-trace.json" \
  go test -p 1 -v -race -count=1 -tags=integration ./without-event-sourcing/integration_test
go run -C .. ./cmd/choreo render \
  -input "$PWD/without-event-sourcing/artifacts/choreography-trace.json" \
  -output "$PWD/without-event-sourcing/artifacts/choreography-map.html"

# Strict spec lint and live trace verification
go run -C .. ./cmd/choreo lint -strict ./examples/without-event-sourcing/specs
go run -C .. ./cmd/choreo verify \
  -spec "$PWD/without-event-sourcing/specs" \
  -trace "$PWD/without-event-sourcing/artifacts/choreography-trace.json"
```
