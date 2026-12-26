# `eventsalsa.dev/choreo/trace` Verified Reference

Every snippet lives strictly inside `integration_test/` (`//go:build integration`). Pass `trace.WithActorExtractor` on `CommandMiddleware` for actor-initiated flows; omit it for internal-only contexts.

## 1. Export Traces via `CHOREO_TRACE_OUT`

```go
rec, err := choreo.NewRecorder()
if err != nil {
	t.Fatalf("new recorder: %v", err)
}
// ... run scenario flows tagged with choreo.WithFlowKey(ctx, "<slug>") ...
if err := rec.WriteSnapshotOrRaw(os.Getenv("CHOREO_TRACE_OUT")); err != nil {
	t.Fatalf("write trace: %v", err)
}
```

Verify with:

```bash
choreo verify -spec ./specs -trace "$TRACE_PATH"
choreo diff -base ./specs -head "$TRACE_PATH"
```

## 2. Event-Sourced Store, Inline Projection & Relay/Policy Reactors

```go
rawStore := storepostgres.NewStore(storeCfg)
tracedStore := trace.WrapEventStore(rec, "ordering", rawStore) // pass rawStore to consumer.New

inlineProj, err := trace.WrapInlineProjection(
	rec,
	"ordering",
	"ordering.order_summaries", // explicit "<bc>.<projection_name>"
	&orderingprojections.OrderSummaryProjection{},
	trace.WithProjectionName("order_summaries"),
)

wrappedRelay, err := trace.WrapReactor(rec, "ordering", relay, trace.WithReactorAsRelay())
wrappedPolicy, err := trace.WrapTxReactor(rec, "ordering", txPolicy, trace.WithPolicyName("FulfillmentPolicy"))

cmdTraceMW, err := trace.CommandMiddleware(rec, "ordering", trace.WithActorExtractor(actorFromCtx))
```

For async projections, wrap with `trace.WrapTxProjection` / `trace.WrapDetachedProjection` (or batch variants) passing `trace.WithReadModel("<bc>.<projection_name>")`.

## 3. State-Based Adapter & Inline Projections

```go
wrappedAdapter, err := trace.WrapStateAdapter(
	rec,
	"invoicing",
	rawAdapter,
	trace.WithStateEventNamer(eventName),
	trace.WithStateInlineProjections(func(id, _ string, _ any) []trace.ProjectionStep {
		return []trace.ProjectionStep{{
			Name:      "invoice_summaries",
			ReadModel: "invoicing.invoice_summaries",
			Operation: "upsert",
			Delivery:  choreo.DeliveryInline,
			Metadata:  map[string]any{"invoiceID": id},
		}}
	}),
)
```

Read pre-minted event `TraceState` inside a test-side outbox wrapper via `trace.StateEventContext(ctx, eventName)`. When deferring spans across a custom `pgx.Tx`, use `buf := trace.NewTxBuffer(rec, "<bc>")` strictly in `integration_test/` (`buf.Commit()` on commit, `buf.Discard()` on rollback)—never pass `TxBuffer` into production packages.

## 4. Contracts, Policies & External Boundaries (Canonical Helpers)

```go
// Outbound cross-context integration contract (decorates real publisher seam):
err := trace.RunOutboundContract(ctx, rec, "ordering", topic, "OrderPlaced Outbound ACL", func(c context.Context) error {
	return innerPub.Publish(topic, msg)
})

// Inbound cross-context integration contract + policy (decorates real subscriber seam):
err := trace.RunInboundContract(ctx, rec, "payments", topic, "OrderPlaced Inbound ACL", msg.Metadata, func(c context.Context) error {
	return trace.RunPolicy(c, rec, "payments", "CollectionPolicy", msg.Metadata, func(polCtx context.Context) error {
		msg.SetContext(polCtx)
		return innerHandler(msg)
	})
})

// Broker-routed follow-up command emitted by a WrapReactor / WrapTxReactor policy:
ctx = trace.ForMessageMetadata(ctx, rec, msg.Metadata, trace.WithPolicy("ordering", "FulfillmentPolicy"))

// Outbound external gateway (real gateway adapter pointed at httptest.Server):
err := trace.RunExternalCall(ctx, rec, "invoicing", "PaymentGateway", func(extCtx context.Context) error {
	return realGateway.RequestPayment(extCtx, req)
}, trace.WithOutboundACL("PaymentGateway Outbound ACL"))

// Inbound external signal (real ingress/webhook handler):
err := trace.RunInboundExternal(ctx, rec, "invoicing", "PaymentGateway", func(aclCtx context.Context) error {
	innerHandler.ServeHTTP(w, r.WithContext(aclCtx))
	return nil
}, trace.WithInboundACL("PaymentGateway Inbound ACL"))
```
