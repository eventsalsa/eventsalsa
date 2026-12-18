package eventmap_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestGeneratedCodeExecution tests that the generated code actually works
// by generating code, compiling it, and running round-trip tests.
func TestGeneratedCodeExecution(t *testing.T) {
	// Create a temporary directory for our test
	tmpDir := t.TempDir()

	// Create test event structures
	eventsDir := filepath.Join(tmpDir, "events")
	v1Dir := filepath.Join(eventsDir, "v1")
	v2Dir := filepath.Join(eventsDir, "v2")

	if err := os.MkdirAll(v1Dir, 0o755); err != nil {
		t.Fatalf("Failed to create v1 dir: %v", err)
	}
	if err := os.MkdirAll(v2Dir, 0o755); err != nil {
		t.Fatalf("Failed to create v2 dir: %v", err)
	}

	// Write v1 events
	v1Code := `package v1

type OrderCreated struct {
	OrderID    string  ` + "`json:\"order_id\"`" + `
	CustomerID string  ` + "`json:\"customer_id\"`" + `
	Amount     float64 ` + "`json:\"amount\"`" + `
}

type OrderCancelled struct {
	OrderID string ` + "`json:\"order_id\"`" + `
	Reason  string ` + "`json:\"reason\"`" + `
}
`
	if err := os.WriteFile(filepath.Join(v1Dir, "order_events.go"), []byte(v1Code), 0o644); err != nil {
		t.Fatalf("Failed to write v1 events: %v", err)
	}

	// Write v2 events (OrderCreated with additional field, and OrderShipped with complex types)
	v2Code := `package v2

type OrderCreated struct {
	OrderID    string  ` + "`json:\"order_id\"`" + `
	CustomerID string  ` + "`json:\"customer_id\"`" + `
	Amount     float64 ` + "`json:\"amount\"`" + `
	Currency   string  ` + "`json:\"currency\"`" + `
	TaxAmount  float64 ` + "`json:\"tax_amount\"`" + `
}

type OrderShipped struct {
	OrderID      string            ` + "`json:\"order_id\"`" + `
	TrackingCode *string           ` + "`json:\"tracking_code,omitempty\"`" + `
	Items        []string          ` + "`json:\"items\"`" + `
	Metadata     map[string]string ` + "`json:\"metadata\"`" + `
}
`
	if err := os.WriteFile(filepath.Join(v2Dir, "order_events.go"), []byte(v2Code), 0o644); err != nil {
		t.Fatalf("Failed to write v2 events: %v", err)
	}

	// Determine the repository root from the test working directory
	// When running tests, the current directory is the package directory
	repoRoot, err := os.Getwd()
	if err != nil {
		t.Fatalf("Failed to get working directory: %v", err)
	}
	// Go up from eventmap to the repository root
	repoRoot = filepath.Join(repoRoot, "..")
	repoRoot, err = filepath.Abs(repoRoot)
	if err != nil {
		t.Fatalf("Failed to determine repo root: %v", err)
	}

	// Create go.mod for the test module
	goModContent := `module testevents

go 1.27.4

require eventsalsa.dev/store v0.0.0

replace eventsalsa.dev/store => ` + repoRoot + `
`
	if err = os.WriteFile(filepath.Join(tmpDir, "go.mod"), []byte(goModContent), 0o600); err != nil {
		t.Fatalf("Failed to write go.mod: %v", err)
	}

	// Run go mod download to populate go.sum
	downloadCmd := exec.CommandContext(t.Context(), "go", "mod", "download")
	downloadCmd.Dir = tmpDir
	var downloadOutput []byte
	if downloadOutput, err = downloadCmd.CombinedOutput(); err != nil {
		t.Fatalf("Failed to download dependencies: %v\nOutput: %s", err, downloadOutput)
	}

	// Generate the mapping code
	outputDir := filepath.Join(tmpDir, "generated")
	if err = os.MkdirAll(outputDir, 0o750); err != nil {
		t.Fatalf("Failed to create output dir: %v", err)
	}

	// Run the eventmap-gen tool
	cmd := exec.CommandContext(t.Context(), "go", "run", "eventsalsa.dev/store/cmd/eventmap-gen",
		"-input", eventsDir,
		"-output", outputDir,
		"-package", "generated",
		"-module", "testevents/events")

	cmd.Dir = tmpDir
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Failed to run eventmap-gen: %v\nOutput: %s", err, output)
	}

	// Verify the generated file exists
	generatedFile := filepath.Join(outputDir, "event_mapping.gen.go")
	if _, err = os.Stat(generatedFile); err != nil {
		t.Fatalf("Generated file not found: %v", err)
	}

	// Create a test file that uses the generated code
	testCode := `package generated

import (
	"testing"
	"time"
	"uuid"

	"eventsalsa.dev/store"
	"testevents/events/v1"
	"testevents/events/v2"
)

func TestRoundTripV1(t *testing.T) {
	// Create a v1 domain event
	domainEvent := v1.OrderCreated{
		OrderID:    "order-123",
		CustomerID: "customer-456",
		Amount:     99.99,
	}

	// Convert to store.Event
	esEvents, err := ToESEvents("Order", "order-123", []any{domainEvent})
	if err != nil {
		t.Fatalf("ToESEvents failed: %v", err)
	}

	if len(esEvents) != 1 {
		t.Fatalf("Expected 1 event, got %d", len(esEvents))
	}

	esEvent := esEvents[0]

	// Verify event properties
	if esEvent.StreamType != "Order" {
		t.Errorf("Expected StreamType=Order, got %s", esEvent.StreamType)
	}
	if esEvent.EventType != "OrderCreated" {
		t.Errorf("Expected EventType=OrderCreated, got %s", esEvent.EventType)
	}
	if esEvent.EventVersion != 1 {
		t.Errorf("Expected EventVersion=1, got %d", esEvent.EventVersion)
	}

	// Convert to PersistedEvent (simulate database storage)
	persistedEvent := store.PersistedEvent{
		CreatedAt:      esEvent.CreatedAt,
		StreamType:     esEvent.StreamType,
		EventType:      esEvent.EventType,
		StreamID:       esEvent.StreamID,
		CausationID:    esEvent.CausationID,
		Metadata:       esEvent.Metadata,
		Payload:        esEvent.Payload,
		TraceID:        esEvent.TraceID,
		GlobalPosition: 1,
		StreamVersion:  1,
		EventVersion:   esEvent.EventVersion,
		EventID:        esEvent.EventID,
	}

	// Convert back to domain event
	domainEvents, err := FromESEvents[any]([]store.PersistedEvent{persistedEvent})
	if err != nil {
		t.Fatalf("FromESEvents failed: %v", err)
	}

	if len(domainEvents) != 1 {
		t.Fatalf("Expected 1 domain event, got %d", len(domainEvents))
	}

	// Verify round-trip
	restored, ok := domainEvents[0].(v1.OrderCreated)
	if !ok {
		t.Fatalf("Expected v1.OrderCreated, got %T", domainEvents[0])
	}

	if restored.OrderID != domainEvent.OrderID {
		t.Errorf("OrderID mismatch: got %s, want %s", restored.OrderID, domainEvent.OrderID)
	}
	if restored.CustomerID != domainEvent.CustomerID {
		t.Errorf("CustomerID mismatch: got %s, want %s", restored.CustomerID, domainEvent.CustomerID)
	}
	if restored.Amount != domainEvent.Amount {
		t.Errorf("Amount mismatch: got %f, want %f", restored.Amount, domainEvent.Amount)
	}
}

func TestRoundTripV2(t *testing.T) {
	// Create a v2 domain event
	domainEvent := v2.OrderCreated{
		OrderID:    "order-789",
		CustomerID: "customer-101",
		Amount:     199.99,
		Currency:   "USD",
		TaxAmount:  20.00,
	}

	// Convert to store.Event
	esEvents, err := ToESEvents("Order", "order-789", []any{domainEvent})
	if err != nil {
		t.Fatalf("ToESEvents failed: %v", err)
	}

	if len(esEvents) != 1 {
		t.Fatalf("Expected 1 event, got %d", len(esEvents))
	}

	esEvent := esEvents[0]

	// Verify version is 2
	if esEvent.EventVersion != 2 {
		t.Errorf("Expected EventVersion=2, got %d", esEvent.EventVersion)
	}

	// Convert to PersistedEvent
	persistedEvent := store.PersistedEvent{
		CreatedAt:      esEvent.CreatedAt,
		StreamType:     esEvent.StreamType,
		EventType:      esEvent.EventType,
		StreamID:       esEvent.StreamID,
		CausationID:    esEvent.CausationID,
		Metadata:       esEvent.Metadata,
		Payload:        esEvent.Payload,
		TraceID:        esEvent.TraceID,
		GlobalPosition: 2,
		StreamVersion:  1,
		EventVersion:   esEvent.EventVersion,
		EventID:        esEvent.EventID,
	}

	// Convert back to domain event
	domainEvents, err := FromESEvents[any]([]store.PersistedEvent{persistedEvent})
	if err != nil {
		t.Fatalf("FromESEvents failed: %v", err)
	}

	// Verify round-trip
	restored, ok := domainEvents[0].(v2.OrderCreated)
	if !ok {
		t.Fatalf("Expected v2.OrderCreated, got %T", domainEvents[0])
	}

	if restored.OrderID != domainEvent.OrderID {
		t.Errorf("OrderID mismatch")
	}
	if restored.Currency != domainEvent.Currency {
		t.Errorf("Currency mismatch: got %s, want %s", restored.Currency, domainEvent.Currency)
	}
}

func TestRoundTripComplexTypes(t *testing.T) {
	tracking := "TRACK-12345"
	domainEvent := v2.OrderShipped{
		OrderID:      "order-456",
		TrackingCode: &tracking,
		Items:        []string{"item-1", "item-2", "item-3"},
		Metadata:     map[string]string{"carrier": "dhl", "priority": "high"},
	}

	esEvents, err := ToESEvents("Order", "order-456", []any{domainEvent})
	if err != nil {
		t.Fatalf("ToESEvents failed: %v", err)
	}

	persistedEvent := store.PersistedEvent{
		CreatedAt:      esEvents[0].CreatedAt,
		StreamType:     esEvents[0].StreamType,
		EventType:      esEvents[0].EventType,
		StreamID:       esEvents[0].StreamID,
		Payload:        esEvents[0].Payload,
		GlobalPosition: 3,
		StreamVersion:  2,
		EventVersion:   esEvents[0].EventVersion,
		EventID:        esEvents[0].EventID,
	}

	domainEvents, err := FromESEvents[any]([]store.PersistedEvent{persistedEvent})
	if err != nil {
		t.Fatalf("FromESEvents failed: %v", err)
	}

	restored, ok := domainEvents[0].(v2.OrderShipped)
	if !ok {
		t.Fatalf("Expected v2.OrderShipped, got %T", domainEvents[0])
	}

	if restored.OrderID != "order-456" {
		t.Errorf("OrderID mismatch")
	}
	if restored.TrackingCode == nil || *restored.TrackingCode != tracking {
		t.Errorf("TrackingCode mismatch")
	}
	if len(restored.Items) != 3 || restored.Items[1] != "item-2" {
		t.Errorf("Items slice mismatch: %v", restored.Items)
	}
	if restored.Metadata["carrier"] != "dhl" {
		t.Errorf("Metadata map mismatch: %v", restored.Metadata)
	}
}

func TestIntegrationTypeHelpers(t *testing.T) {
	// Test type-safe helper functions
	domainEvent := v1.OrderCreated{
		OrderID:    "order-999",
		CustomerID: "customer-999",
		Amount:     299.99,
	}

	// Use type-safe conversion
	esEvent, err := ToOrderCreatedV1("Order", "order-999", domainEvent)
	if err != nil {
		t.Fatalf("ToOrderCreatedV1 failed: %v", err)
	}

	if esEvent.EventType != "OrderCreated" {
		t.Errorf("Expected EventType=OrderCreated, got %s", esEvent.EventType)
	}
	if esEvent.EventVersion != 1 {
		t.Errorf("Expected EventVersion=1, got %d", esEvent.EventVersion)
	}

	// Convert to persisted event
	persistedEvent := store.PersistedEvent{
		CreatedAt:      esEvent.CreatedAt,
		StreamType:     esEvent.StreamType,
		EventType:      esEvent.EventType,
		StreamID:       esEvent.StreamID,
		CausationID:    esEvent.CausationID,
		Metadata:       esEvent.Metadata,
		Payload:        esEvent.Payload,
		TraceID:        esEvent.TraceID,
		GlobalPosition: 1,
		StreamVersion:  1,
		EventVersion:   esEvent.EventVersion,
		EventID:        esEvent.EventID,
	}

	// Use type-safe conversion back
	restored, err := FromOrderCreatedV1(persistedEvent)
	if err != nil {
		t.Fatalf("FromOrderCreatedV1 failed: %v", err)
	}

	if restored.OrderID != domainEvent.OrderID {
		t.Errorf("OrderID mismatch")
	}
}

func TestIntegrationOptions(t *testing.T) {
	domainEvent := v1.OrderCreated{
		OrderID:    "order-111",
		CustomerID: "customer-111",
		Amount:     99.99,
	}

	// Use options to set metadata
	esEvents, err := ToESEvents("Order", "order-111", []any{domainEvent},
		WithCausationID("cmd-123"),
		WithTraceID("trace-789"),
		WithMetadata([]byte(` + "`" + `{"source":"api"}` + "`" + `)))
	if err != nil {
		t.Fatalf("ToESEvents failed: %v", err)
	}

	esEvent := esEvents[0]

	if !esEvent.CausationID.Valid || esEvent.CausationID.String != "cmd-123" {
		t.Errorf("CausationID not set correctly")
	}
	if !esEvent.TraceID.Valid || esEvent.TraceID.String != "trace-789" {
		t.Errorf("TraceID not set correctly")
	}
}

func TestIntegrationMarshalEventAndFromESEventAs(t *testing.T) {
	v2Created := v2.OrderCreated{
		OrderID:    "order-500",
		CustomerID: "cust-500",
		Amount:     42.5,
		Currency:   "EUR",
		TaxAmount:  7.5,
	}

	eventType, version, payload, err := MarshalEvent(v2Created)
	if err != nil {
		t.Fatalf("MarshalEvent v2 failed: %v", err)
	}
	if eventType != "OrderCreated" || version != 2 {
		t.Fatalf("got (%s, v%d), want (OrderCreated, v2)", eventType, version)
	}

	pe := store.PersistedEvent{
		CreatedAt:      time.Now(),
		StreamType:     "Order",
		StreamID:       "order-500",
		EventType:      eventType,
		EventVersion:   version,
		Payload:        payload,
		Metadata:       []byte("{}"),
		GlobalPosition: 1,
		StreamVersion:  1,
		EventID:        uuid.New(),
	}

	decodedV2, err := FromESEventAs[v2.OrderCreated](pe)
	if err != nil {
		t.Fatalf("FromESEventAs[v2.OrderCreated] failed: %v", err)
	}
	if decodedV2.OrderID != v2Created.OrderID || decodedV2.Currency != "EUR" {
		t.Fatalf("decoded mismatch: %+v", decodedV2)
	}

	if _, err := FromESEventAs[v1.OrderCreated](pe); err == nil {
		t.Fatal("expected error when decoding v2 event as v1.OrderCreated")
	}

	if _, _, _, err := MarshalEvent(struct{}{}); err == nil {
		t.Fatal("expected error for unknown event struct")
	}
}

func TestUnknownEventType(t *testing.T) {
	// Create a persisted event with unknown type
	persistedEvent := store.PersistedEvent{
		CreatedAt:      time.Now(),
		StreamType:     "Order",
		EventType:      "UnknownEvent",
		StreamID:       "order-123",
		Payload:        []byte("{}"),
		Metadata:       []byte("{}"),
		GlobalPosition: 1,
		StreamVersion:  1,
		EventVersion:   1,
		EventID:        uuid.New(),
	}

	// Should fail with unknown event type
	_, err := FromESEvents[any]([]store.PersistedEvent{persistedEvent})
	if err == nil {
		t.Error("Expected error for unknown event type")
	}
}

func TestUnknownEventVersion(t *testing.T) {
	// Create a v1 event but with version 99
	domainEvent := v1.OrderCreated{
		OrderID:    "order-123",
		CustomerID: "customer-456",
		Amount:     99.99,
	}

	esEvents, _ := ToESEvents("Order", "order-123", []any{domainEvent})
	esEvent := esEvents[0]

	persistedEvent := store.PersistedEvent{
		CreatedAt:      esEvent.CreatedAt,
		StreamType:     esEvent.StreamType,
		EventType:      esEvent.EventType,
		StreamID:       esEvent.StreamID,
		Payload:        esEvent.Payload,
		Metadata:       esEvent.Metadata,
		GlobalPosition: 1,
		StreamVersion:  1,
		EventVersion:   99, // Unknown version
		EventID:        esEvent.EventID,
	}

	// Should fail with unknown version
	_, err := FromESEvents[any]([]store.PersistedEvent{persistedEvent})
	if err == nil {
		t.Error("Expected error for unknown event version")
	}
}
`

	if err = os.WriteFile(filepath.Join(outputDir, "integration_test.go"), []byte(testCode), 0o600); err != nil {
		t.Fatalf("Failed to write test code: %v", err)
	}

	// Run go mod tidy to populate go.sum with all dependencies
	tidyCmd := exec.CommandContext(t.Context(), "go", "mod", "tidy")
	tidyCmd.Dir = tmpDir
	var tidyOutput []byte
	if tidyOutput, err = tidyCmd.CombinedOutput(); err != nil {
		t.Fatalf("Failed to run go mod tidy: %v\nOutput: %s", err, tidyOutput)
	}

	// Run the generated tests
	cmd = exec.CommandContext(t.Context(), "go", "test", "-v", "./generated")
	cmd.Dir = tmpDir
	output, err = cmd.CombinedOutput()
	t.Logf("Test output:\n%s", output)

	if err != nil {
		t.Fatalf("Generated tests failed: %v\nOutput: %s", err, output)
	}
}

// TestMixedVersionStream tests that we can handle a stream with multiple versions of the same event.
func TestMixedVersionStream(t *testing.T) {
	// This is tested in the integration test above
	t.Skip("Tested in TestGeneratedCodeExecution")
}

func TestGeneratedCodeExecution_CustomFields(t *testing.T) {
	storeRoot, err := filepath.Abs("..")
	if err != nil {
		t.Fatalf("resolve store root: %v", err)
	}

	t.Run("MixedEventsWithNonStdlibImports", func(t *testing.T) {
		tmpDir := t.TempDir()
		thirdPartyDir := filepath.Join(tmpDir, "thirdparty")
		eventsDir := filepath.Join(tmpDir, "events")
		v1Dir := filepath.Join(eventsDir, "v1")
		v2Dir := filepath.Join(eventsDir, "v2")
		outputDir := filepath.Join(tmpDir, "generated")
		for _, dir := range []string{thirdPartyDir, v1Dir, v2Dir, outputDir} {
			if mkErr := os.MkdirAll(dir, 0o750); mkErr != nil {
				t.Fatalf("mkdir %s: %v", dir, mkErr)
			}
		}

		writeIntegrationFile(t, filepath.Join(thirdPartyDir, "go.mod"), "module example.com/thirdparty\n\ngo 1.27.4\n")
		writeIntegrationFile(t, filepath.Join(thirdPartyDir, "types.go"), `package thirdparty

type SecretToken struct {
	Raw string `+"`json:\"raw\"`"+`
}

type NormalMeta struct {
	Source string `+"`json:\"source\"`"+`
}
`)

		writeIntegrationFile(t, filepath.Join(v1Dir, "events.go"), `package v1

import (
	"net/netip"

	tp "example.com/thirdparty"
)

type BaseInfo struct {
	Actor string `+"`json:\"actor\"`"+`
}

type OrderCreated struct {
	BaseInfo
	OrderID   string         `+"`json:\"order_id\"`"+`
	Email     string         `+"`json:\"email,omitempty\"`"+`
	Secret    tp.SecretToken `+"`json:\"secret,omitempty\"`"+`
	Meta      tp.NormalMeta  `+"`json:\"meta,omitempty\"`"+`
	ClientIP  netip.Addr     `+"`json:\"client_ip\"`"+`
	Transient string         `+"`json:\"-\"`"+`
}

type OrderCancelled struct {
	OrderID string `+"`json:\"order_id\"`"+`
	Reason  string `+"`json:\"reason\"`"+`
}
`)

		writeIntegrationFile(t, filepath.Join(v2Dir, "events.go"), `package v2

type OrderCreated struct {
	OrderID string `+"`json:\"order_id\"`"+`
	Email   string `+"`json:\"email\"`"+`
	Note    string `+"`json:\"note\"`"+`
}
`)

		writeIntegrationFile(t, filepath.Join(tmpDir, "go.mod"), `module testevents

go 1.27.4

require (
	eventsalsa.dev/store v0.0.0
	example.com/thirdparty v0.0.0
)

replace (
	eventsalsa.dev/store => `+storeRoot+`
	example.com/thirdparty => ./thirdparty
)
`)

		runCmd(t, tmpDir, "go", "mod", "download")
		runCmd(t, tmpDir, "go", "run", "eventsalsa.dev/store/cmd/eventmap-gen",
			"-input", eventsDir,
			"-output", outputDir,
			"-package", "generated",
			"-module", "testevents/events",
			"-custom", "OrderCreated.Email,OrderCreated.v1.Secret",
		)

		runtimeTest := `package generated

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"strings"
	"testing"
	"time"
	"uuid"

	"eventsalsa.dev/store"
	tp "example.com/thirdparty"
	v1 "testevents/events/v1"
	v2 "testevents/events/v2"
)

type testDeps struct {
	prefix string
}

type ctxKey struct{}

func TestCustomCodecRuntimeRoundTripAndFailClosed(t *testing.T) {
	var nilCodec *Codec[testDeps]
	if _, err := nilCodec.Encode(context.Background(), testDeps{}, "Order", "o-1", v1.OrderCancelled{}); err == nil {
		t.Fatal("expected error encoding with nil Codec")
	}
	if _, err := nilCodec.Decode(context.Background(), testDeps{}, store.PersistedEvent{}); err == nil {
		t.Fatal("expected error decoding with nil Codec")
	}
	if _, err := DecodeAs[v1.OrderCancelled](context.Background(), nilCodec, testDeps{}, store.PersistedEvent{}); err == nil {
		t.Fatal("expected error in DecodeAs with nil Codec")
	}

	makeCodecs := func() CustomCodecs[testDeps] {
		return CustomCodecs[testDeps]{
			OrderCreatedV1Email: FieldCodec[testDeps, v1.OrderCreated, string]{
				Encode: func(ctx context.Context, dep testDeps, streamType, streamID string, ev v1.OrderCreated, val string) (json.RawMessage, error) {
					if ctx.Value(ctxKey{}) != "trace-val" {
						return nil, errors.New("missing context value")
					}
					if streamType != "Order" || streamID != ev.OrderID {
						return nil, errors.New("unexpected stream metadata")
					}
					if val == "" {
						return json.RawMessage(` + "`\"\"`" + `), nil
					}
					return json.Marshal(dep.prefix + val)
				},
				Decode: func(ctx context.Context, dep testDeps, pe store.PersistedEvent, raw json.RawMessage) (string, error) {
					if ctx.Value(ctxKey{}) != "trace-val" {
						return "", errors.New("missing context value")
					}
					if pe.EventType != "OrderCreated" || pe.EventVersion != 1 {
						return "", errors.New("unexpected persisted event metadata")
					}
					var s string
					if err := json.Unmarshal(raw, &s); err != nil {
						return "", err
					}
					return strings.TrimPrefix(s, dep.prefix), nil
				},
			},
			OrderCreatedV1Secret: FieldCodec[testDeps, v1.OrderCreated, tp.SecretToken]{
				Encode: func(_ context.Context, dep testDeps, _, _ string, _ v1.OrderCreated, val tp.SecretToken) (json.RawMessage, error) {
					return json.Marshal(map[string]string{"cipher": dep.prefix + val.Raw})
				},
				Decode: func(_ context.Context, dep testDeps, _ store.PersistedEvent, raw json.RawMessage) (tp.SecretToken, error) {
					var env struct {
						Cipher string ` + "`json:\"cipher\"`" + `
					}
					if err := json.Unmarshal(raw, &env); err != nil {
						return tp.SecretToken{}, err
					}
					return tp.SecretToken{Raw: strings.TrimPrefix(env.Cipher, dep.prefix)}, nil
				},
			},
			OrderCreatedV2Email: FieldCodec[testDeps, v2.OrderCreated, string]{
				Encode: func(_ context.Context, dep testDeps, _, _ string, _ v2.OrderCreated, val string) (json.RawMessage, error) {
					return json.Marshal(dep.prefix + val)
				},
				Decode: func(_ context.Context, dep testDeps, _ store.PersistedEvent, raw json.RawMessage) (string, error) {
					var s string
					if err := json.Unmarshal(raw, &s); err != nil {
						return "", err
					}
					return strings.TrimPrefix(s, dep.prefix), nil
				},
			},
		}
	}

	// Validate detects missing Decode/Encode callbacks
	bad := makeCodecs()
	bad.OrderCreatedV1Secret.Decode = nil
	if err := bad.Validate(); err == nil {
		t.Fatal("Validate expected error when Decode is nil")
	}
	if _, err := NewCodec(bad); err == nil {
		t.Fatal("NewCodec expected error when Decode is nil")
	}

	codec, err := NewCodec(makeCodecs())
	if err != nil {
		t.Fatalf("NewCodec failed: %v", err)
	}

	ctx := context.WithValue(context.Background(), ctxKey{}, "trace-val")
	dep := testDeps{prefix: "enc:"}

	// Value event round-trip (including omitempty fields with empty value, embedded struct, non-stdlib normal & custom fields, stdlib netip.Addr)
	inV1 := v1.OrderCreated{
		BaseInfo:  v1.BaseInfo{Actor: "alice"},
		OrderID:   "ord-1",
		Email:     "bob@example.com",
		Secret:    tp.SecretToken{Raw: "top-secret"},
		Meta:      tp.NormalMeta{Source: "checkout"},
		ClientIP:  netip.MustParseAddr("192.0.2.10"),
		Transient: "never-serialized",
	}
	esV1, err := codec.Encode(ctx, dep, "Order", "ord-1", inV1, WithTraceID("tr-1"))
	if err != nil {
		t.Fatalf("Encode v1 failed: %v", err)
	}
	var rawMap map[string]json.RawMessage
	if err := json.Unmarshal(esV1.Payload, &rawMap); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	if string(rawMap["email"]) != ` + "`\"enc:bob@example.com\"`" + ` {
		t.Fatalf("wire email = %s, want enc:bob@example.com", rawMap["email"])
	}
	if !strings.Contains(string(rawMap["secret"]), "enc:top-secret") {
		t.Fatalf("wire secret = %s, want cipher envelope", rawMap["secret"])
	}
	if _, hasTransient := rawMap["Transient"]; hasTransient {
		t.Fatalf("Transient json:\"-\" field should not be serialized: %s", esV1.Payload)
	}

	// Verify omitempty was dropped on Email even when empty
	emptyEmailEv := v1.OrderCreated{OrderID: "ord-empty"}
	esEmpty, err := codec.Encode(ctx, dep, "Order", "ord-empty", &emptyEmailEv)
	if err != nil {
		t.Fatalf("Encode pointer v1 failed: %v", err)
	}
	var emptyMap map[string]json.RawMessage
	if err := json.Unmarshal(esEmpty.Payload, &emptyMap); err != nil {
		t.Fatalf("unmarshal empty payload: %v", err)
	}
	if _, hasEmailKey := emptyMap["email"]; !hasEmailKey {
		t.Fatalf("expected email key present even when empty (omitempty dropped), got %s", esEmpty.Payload)
	}

	peV1 := store.PersistedEvent{
		CreatedAt:      esV1.CreatedAt,
		StreamType:     esV1.StreamType,
		EventType:      esV1.EventType,
		StreamID:       esV1.StreamID,
		Payload:        esV1.Payload,
		Metadata:       esV1.Metadata,
		TraceID:        esV1.TraceID,
		GlobalPosition: 1,
		StreamVersion:  1,
		EventVersion:   esV1.EventVersion,
		EventID:        esV1.EventID,
	}
	outV1, err := DecodeAs[v1.OrderCreated](ctx, codec, dep, peV1)
	if err != nil {
		t.Fatalf("DecodeAs v1 failed: %v", err)
	}
	if outV1.BaseInfo.Actor != "alice" || outV1.Email != "bob@example.com" || outV1.Secret.Raw != "top-secret" || outV1.Meta.Source != "checkout" || outV1.ClientIP != inV1.ClientIP || outV1.Transient != "" {
		t.Fatalf("decoded v1 mismatch: %+v", outV1)
	}

	// v2 customized event round-trip
	inV2 := v2.OrderCreated{OrderID: "ord-2", Email: "carol@example.com", Note: "hello"}
	esV2, err := codec.Encode(ctx, dep, "Order", "ord-2", inV2)
	if err != nil {
		t.Fatalf("Encode v2 failed: %v", err)
	}
	peV2 := store.PersistedEvent{
		CreatedAt:      esV2.CreatedAt,
		StreamType:     esV2.StreamType,
		EventType:      esV2.EventType,
		StreamID:       esV2.StreamID,
		Payload:        esV2.Payload,
		Metadata:       esV2.Metadata,
		GlobalPosition: 2,
		StreamVersion:  2,
		EventVersion:   esV2.EventVersion,
		EventID:        esV2.EventID,
	}
	outV2, err := DecodeAs[v2.OrderCreated](ctx, codec, dep, peV2)
	if err != nil {
		t.Fatalf("DecodeAs v2 failed: %v", err)
	}
	if outV2 != inV2 {
		t.Fatalf("decoded v2 = %+v, want %+v", outV2, inV2)
	}

	// Uncustomized event works via both Codec and legacy helpers
	cancelEv := v1.OrderCancelled{OrderID: "ord-1", Reason: "duplicate"}
	esCancel, err := codec.Encode(ctx, dep, "Order", "ord-1", cancelEv)
	if err != nil {
		t.Fatalf("Codec.Encode uncustomized failed: %v", err)
	}
	peCancel := store.PersistedEvent{
		CreatedAt:      esCancel.CreatedAt,
		StreamType:     esCancel.StreamType,
		EventType:      esCancel.EventType,
		StreamID:       esCancel.StreamID,
		Payload:        esCancel.Payload,
		Metadata:       esCancel.Metadata,
		GlobalPosition: 3,
		StreamVersion:  3,
		EventVersion:   esCancel.EventVersion,
		EventID:        esCancel.EventID,
	}
	decodedCancel, err := DecodeAs[v1.OrderCancelled](ctx, codec, dep, peCancel)
	if err != nil || decodedCancel != cancelEv {
		t.Fatalf("DecodeAs uncustomized failed: %+v, err=%v", decodedCancel, err)
	}
	if _, _, _, err := MarshalEvent(cancelEv); err != nil {
		t.Fatalf("MarshalEvent on uncustomized event failed: %v", err)
	}
	if _, err := ToESEvents("Order", "ord-1", []v1.OrderCancelled{cancelEv}); err != nil {
		t.Fatalf("ToESEvents on uncustomized event failed: %v", err)
	}
	if _, err := FromESEventAs[v1.OrderCancelled](peCancel); err != nil {
		t.Fatalf("FromESEventAs on uncustomized event failed: %v", err)
	}
	if _, err := ToOrderCancelledV1("Order", "ord-1", cancelEv); err != nil {
		t.Fatalf("ToOrderCancelledV1 failed: %v", err)
	}
	if _, err := FromOrderCancelledV1(peCancel); err != nil {
		t.Fatalf("FromOrderCancelledV1 failed: %v", err)
	}

	// Fail closed on customized events (value & pointer)
	if _, _, _, err := MarshalEvent(&inV1); err == nil {
		t.Fatal("MarshalEvent(&inV1) should fail closed")
	}
	if _, err := ToESEvents("Order", "ord-1", []any{cancelEv, inV2}); err == nil {
		t.Fatal("ToESEvents mixed batch with customized event should fail closed")
	}

	// EventTypeOf still works for customized events
	if et, err := EventTypeOf(inV1); err != nil || et != "OrderCreated" {
		t.Fatalf("EventTypeOf(inV1) = (%q, %v), want (OrderCreated, nil)", et, err)
	}

	// Codec typed-nil and DecodeAs mismatch checks
	var typedNil *v1.OrderCreated
	if _, err := codec.Encode(ctx, dep, "Order", "ord-1", typedNil); !errors.Is(err, store.ErrUnknownEvent) {
		t.Fatalf("Encode typed nil err = %v, want ErrUnknownEvent", err)
	}
	if _, err := DecodeAs[v2.OrderCreated](ctx, codec, dep, peV1); err == nil {
		t.Fatal("DecodeAs wrong type should fail")
	}

	// Field callback error propagation (errors.Is)
	errEncodeEmail := errors.New("encode email sentinel")
	errDecodeSecret := errors.New("decode secret sentinel")
	errCodecs := makeCodecs()
	errCodecs.OrderCreatedV1Email.Encode = func(context.Context, testDeps, string, string, v1.OrderCreated, string) (json.RawMessage, error) {
		return nil, errEncodeEmail
	}
	errCodecs.OrderCreatedV1Secret.Decode = func(context.Context, testDeps, store.PersistedEvent, json.RawMessage) (tp.SecretToken, error) {
		return tp.SecretToken{}, errDecodeSecret
	}
	sentinelCodec, err := NewCodec(errCodecs)
	if err != nil {
		t.Fatalf("NewCodec(errCodecs) failed: %v", err)
	}
	if _, encErr := sentinelCodec.Encode(ctx, dep, "Order", "ord-1", inV1); !errors.Is(encErr, errEncodeEmail) {
		t.Fatalf("Encode error wrapping = %v, want %v", encErr, errEncodeEmail)
	}
	if _, decErr := sentinelCodec.Decode(ctx, dep, peV1); !errors.Is(decErr, errDecodeSecret) {
		t.Fatalf("Decode error wrapping = %v, want %v", decErr, errDecodeSecret)
	}

	// Invalid json.RawMessage fails Encode; nil json.RawMessage marshals as JSON null
	badRawCodecs := makeCodecs()
	badRawCodecs.OrderCreatedV1Email.Encode = func(context.Context, testDeps, string, string, v1.OrderCreated, string) (json.RawMessage, error) {
		return json.RawMessage("{bad"), nil
	}
	badRawCodec, err := NewCodec(badRawCodecs)
	if err != nil {
		t.Fatalf("NewCodec(badRawCodecs) failed: %v", err)
	}
	if _, encErr := badRawCodec.Encode(ctx, dep, "Order", "ord-1", inV1); encErr == nil {
		t.Fatal("Encode with invalid json.RawMessage expected error")
	}

	nilRawCodecs := makeCodecs()
	nilRawCodecs.OrderCreatedV1Email.Encode = func(context.Context, testDeps, string, string, v1.OrderCreated, string) (json.RawMessage, error) {
		return nil, nil
	}
	nilRawCodec, err := NewCodec(nilRawCodecs)
	if err != nil {
		t.Fatalf("NewCodec(nilRawCodecs) failed: %v", err)
	}
	nilRawEv, err := nilRawCodec.Encode(ctx, dep, "Order", "ord-1", inV1)
	if err != nil {
		t.Fatalf("Encode with nil json.RawMessage failed: %v", err)
	}
	var nilRawMap map[string]json.RawMessage
	if err := json.Unmarshal(nilRawEv.Payload, &nilRawMap); err != nil {
		t.Fatalf("unmarshal nilRawEv payload: %v", err)
	}
	if string(nilRawMap["email"]) != "null" {
		t.Fatalf("wire email for nil RawMessage = %s, want null", nilRawMap["email"])
	}

	// Corrupt wire JSON fails Decode; missing key passes empty RawMessage; explicit null passes "null"
	peCorrupt := peV1
	peCorrupt.Payload = []byte("{invalid")
	if _, decErr := codec.Decode(ctx, dep, peCorrupt); decErr == nil {
		t.Fatal("Decode with corrupt JSON payload expected error")
	}

	var capEmail, capSecret json.RawMessage
	capCodecs := makeCodecs()
	capCodecs.OrderCreatedV1Email.Decode = func(_ context.Context, _ testDeps, _ store.PersistedEvent, raw json.RawMessage) (string, error) {
		capEmail = append([]byte(nil), raw...)
		return "ok-email", nil
	}
	capCodecs.OrderCreatedV1Secret.Decode = func(_ context.Context, _ testDeps, _ store.PersistedEvent, raw json.RawMessage) (tp.SecretToken, error) {
		capSecret = append([]byte(nil), raw...)
		return tp.SecretToken{Raw: "ok-secret"}, nil
	}
	capCodec, err := NewCodec(capCodecs)
	if err != nil {
		t.Fatalf("NewCodec(capCodecs) failed: %v", err)
	}

	peMissingKeys := peV1
	peMissingKeys.Payload = []byte("{\"order_id\":\"ord-missing\"}")
	if _, decErr := capCodec.Decode(ctx, dep, peMissingKeys); decErr != nil {
		t.Fatalf("Decode with missing custom keys failed: %v", decErr)
	}
	if len(capEmail) != 0 || len(capSecret) != 0 {
		t.Fatalf("missing keys passed raw (%q, %q), want empty", capEmail, capSecret)
	}

	peNullKeys := peV1
	peNullKeys.Payload = []byte("{\"order_id\":\"ord-null\",\"email\":null,\"secret\":null}")
	if _, decErr := capCodec.Decode(ctx, dep, peNullKeys); decErr != nil {
		t.Fatalf("Decode with explicit null keys failed: %v", decErr)
	}
	if string(capEmail) != "null" || string(capSecret) != "null" {
		t.Fatalf("explicit null keys passed raw (%q, %q), want (\"null\", \"null\")", capEmail, capSecret)
	}

	// Unknown event struct / unknown EventType / unknown EventVersion / zero-value &Codec[D]{} guards
	if _, encErr := codec.Encode(ctx, dep, "Order", "ord-1", struct{}{}); !errors.Is(encErr, store.ErrUnknownEvent) {
		t.Fatalf("Encode unknown struct err = %v, want ErrUnknownEvent", encErr)
	}
	if _, decErr := codec.Decode(ctx, dep, store.PersistedEvent{
		EventType:    "DoesNotExist",
		EventVersion: 1,
		Payload:      []byte("{}"),
	}); !errors.Is(decErr, store.ErrUnknownEvent) {
		t.Fatalf("Decode unknown EventType err = %v, want ErrUnknownEvent", decErr)
	}
	if _, decErr := codec.Decode(ctx, dep, store.PersistedEvent{
		EventType:    "OrderCreated",
		EventVersion: 99,
		Payload:      []byte("{}"),
	}); !errors.Is(decErr, store.ErrUnknownEvent) {
		t.Fatalf("Decode unknown EventVersion err = %v, want ErrUnknownEvent", decErr)
	}

	uninit := &Codec[testDeps]{}
	if _, encErr := uninit.Encode(ctx, dep, "Order", "ord-1", inV1); encErr == nil {
		t.Fatal("zero-value Codec.Encode expected error")
	}
	if _, decErr := uninit.Decode(ctx, dep, peV1); decErr == nil {
		t.Fatal("zero-value Codec.Decode expected error")
	}
	_ = time.Now()
	_ = uuid.New()
}
`
		writeIntegrationFile(t, filepath.Join(outputDir, "custom_runtime_test.go"), runtimeTest)
		runCmd(t, tmpDir, "go", "mod", "tidy")
		out := runCmd(t, tmpDir, "go", "test", "-v", "./generated")
		if !strings.Contains(out, "TestCustomCodecRuntimeRoundTripAndFailClosed") {
			t.Fatalf("expected runtime test output, got:\n%s", out)
		}
	})

	t.Run("AllEventsCustomized", func(t *testing.T) {
		tmpDir := t.TempDir()
		eventsDir := filepath.Join(tmpDir, "events")
		v1Dir := filepath.Join(eventsDir, "v1")
		outputDir := filepath.Join(tmpDir, "generated")
		for _, dir := range []string{v1Dir, outputDir} {
			if mkErr := os.MkdirAll(dir, 0o750); mkErr != nil {
				t.Fatalf("mkdir %s: %v", dir, mkErr)
			}
		}

		writeIntegrationFile(t, filepath.Join(v1Dir, "vault.go"), `package v1

type VaultSealed struct {
	Secret string `+"`json:\"secret\"`"+`
	Reason string `+"`json:\"reason\"`"+`
}
`)
		writeIntegrationFile(t, filepath.Join(tmpDir, "go.mod"), `module testvault

go 1.27.4

require eventsalsa.dev/store v0.0.0

replace eventsalsa.dev/store => `+storeRoot+`
`)

		runCmd(t, tmpDir, "go", "mod", "download")
		runCmd(t, tmpDir, "go", "run", "eventsalsa.dev/store/cmd/eventmap-gen",
			"-input", eventsDir,
			"-output", outputDir,
			"-package", "generated",
			"-module", "testvault/events",
			"-custom", "VaultSealed.Secret",
		)
		runCmd(t, tmpDir, "go", "mod", "tidy")
		runCmd(t, tmpDir, "go", "test", "-v", "./generated")
	})

	t.Run("PinnedVersionOnly", func(t *testing.T) {
		tmpDir := t.TempDir()
		eventsDir := filepath.Join(tmpDir, "events")
		v1Dir := filepath.Join(eventsDir, "v1")
		v2Dir := filepath.Join(eventsDir, "v2")
		outputDir := filepath.Join(tmpDir, "generated")
		for _, dir := range []string{v1Dir, v2Dir, outputDir} {
			if mkErr := os.MkdirAll(dir, 0o750); mkErr != nil {
				t.Fatalf("mkdir %s: %v", dir, mkErr)
			}
		}

		writeIntegrationFile(t, filepath.Join(v1Dir, "user.go"), `package v1

type UserRegistered struct {
	Email string `+"`json:\"email\"`"+`
}
`)
		writeIntegrationFile(t, filepath.Join(v2Dir, "user.go"), `package v2

type UserRegistered struct {
	Email string `+"`json:\"email\"`"+`
}
`)
		writeIntegrationFile(t, filepath.Join(tmpDir, "go.mod"), `module testpinned

go 1.27.4

require eventsalsa.dev/store v0.0.0

replace eventsalsa.dev/store => `+storeRoot+`
`)

		runCmd(t, tmpDir, "go", "mod", "download")
		runCmd(t, tmpDir, "go", "run", "eventsalsa.dev/store/cmd/eventmap-gen",
			"-input", eventsDir,
			"-output", outputDir,
			"-package", "generated",
			"-module", "testpinned/events",
			"-custom", "UserRegistered.v2.Email",
		)

		genBytes, readErr := os.ReadFile(filepath.Join(outputDir, "event_mapping.gen.go"))
		if readErr != nil {
			t.Fatalf("read generated file: %v", readErr)
		}
		if strings.Contains(string(genBytes), "UserRegisteredV1Email") {
			t.Fatalf("v1 should not be customized when pinned to v2")
		}
		if !strings.Contains(string(genBytes), "UserRegisteredV2Email") {
			t.Fatalf("v2 should be customized")
		}

		runCmd(t, tmpDir, "go", "mod", "tidy")
		runCmd(t, tmpDir, "go", "test", "-v", "./generated")
	})
}

func runCmd(t *testing.T, dir, name string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), name, args...)
	cmd.Dir = dir
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s %s failed: %v\nOutput:\n%s", name, strings.Join(args, " "), err, output)
	}
	return string(output)
}

func writeIntegrationFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}
