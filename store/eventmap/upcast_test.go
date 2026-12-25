package eventmap_test

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"eventsalsa.dev/store/eventmap"
)

func TestParseUpcastSpecs(t *testing.T) {
	t.Parallel()

	specs, err := eventmap.ParseUpcastSpecs("")
	if err != nil || specs != nil {
		t.Fatalf("empty input: got (%v, %v), want (nil, nil)", specs, err)
	}

	got, err := eventmap.ParseUpcastSpecs("OrderPlaced, ExpenseApproved.v1->v2 , ItemShipped.v2->v4")
	if err != nil {
		t.Fatalf("ParseUpcastSpecs valid: %v", err)
	}
	want := []eventmap.UpcastSpec{
		{Event: "OrderPlaced"},
		{Event: "ExpenseApproved", FromVersion: 1, ToVersion: 2},
		{Event: "ItemShipped", FromVersion: 2, ToVersion: 4},
	}
	if len(got) != len(want) {
		t.Fatalf("len = %d, want %d (%+v)", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("spec[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}

	invalid := []string{
		"   ",
		"123Bad",
		"Order.v1",
		"Order.v1.v2",
		"Order.v1->v2->v3",
		"Order.v0->v1",
		"Order.v01->v2",
		"Order.1->v2",
		"Order.v2->v2",
		"Order.v3->v2",
		"Order.v1->bad",
		"Bad-Name.v1->v2",
	}
	for _, raw := range invalid {
		t.Run(raw, func(t *testing.T) {
			t.Parallel()
			if _, parseErr := eventmap.ParseUpcastSpec(raw); parseErr == nil {
				t.Fatalf("ParseUpcastSpec(%q) expected error, got nil", raw)
			}
		})
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func setupVersionedEventsFixture(t *testing.T, includeV2, includeV3 bool) (modRoot, eventsDir, outDir string) {
	t.Helper()

	modRoot = t.TempDir()
	eventsDir = filepath.Join(modRoot, "events")
	outDir = filepath.Join(modRoot, "generated")

	repoStoreDir, err := filepath.Abs("..")
	if err != nil {
		t.Fatalf("abs store dir: %v", err)
	}

	goMod := "module example.com/upcasttest\n\n" +
		"go 1.27.4\n\n" +
		"require eventsalsa.dev/store v0.0.0\n\n" +
		"replace eventsalsa.dev/store => " + repoStoreDir + "\n"
	writeFile(t, filepath.Join(modRoot, "go.mod"), goMod)
	if sumBytes, sumErr := os.ReadFile(filepath.Join(repoStoreDir, "go.sum")); sumErr == nil {
		writeFile(t, filepath.Join(modRoot, "go.sum"), string(sumBytes))
	}

	writeFile(t, filepath.Join(eventsDir, "v1", "order_placed.go"), `package v1

type OrderPlaced struct {
	OrderID string `+"`json:\"order_id\"`"+`
	Email   string `+"`json:\"email\"`"+`
}

type SingleEvent struct {
	ID string `+"`json:\"id\"`"+`
}
`)
	if includeV2 {
		writeFile(t, filepath.Join(eventsDir, "v2", "order_placed.go"), `package v2

type OrderPlaced struct {
	OrderID  string `+"`json:\"order_id\"`"+`
	Email    string `+"`json:\"email\"`"+`
	Currency string `+"`json:\"currency\"`"+`
}
`)
	}
	if includeV3 {
		writeFile(t, filepath.Join(eventsDir, "v3", "order_placed.go"), `package v3

type OrderPlaced struct {
	OrderID    string `+"`json:\"order_id\"`"+`
	Email      string `+"`json:\"email\"`"+`
	Currency   string `+"`json:\"currency\"`"+`
	CostCenter string `+"`json:\"cost_center\"`"+`
}
`)
	}
	return modRoot, eventsDir, outDir
}

func runGeneratedGoTest(t *testing.T, modRoot string) {
	t.Helper()
	// Copy go.sum from store module if present so local replace builds cleanly offline.
	cmd := exec.CommandContext(t.Context(), "go", "test", "-mod=mod", "-race", "-count=1", "./generated")
	cmd.Dir = modRoot
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Run(); err != nil {
		t.Fatalf("go test ./generated failed: %v\n%s", err, out.String())
	}
}

func TestGenerate_UpcastValidationErrors(t *testing.T) {
	t.Parallel()

	_, eventsDir, outDir := setupVersionedEventsFixture(t, true, true)
	cases := []struct {
		name    string
		upcasts []eventmap.UpcastSpec
		wantErr string
	}{
		{
			name:    "unknown event",
			upcasts: []eventmap.UpcastSpec{{Event: "Missing"}},
			wantErr: "unknown event",
		},
		{
			name:    "single version shorthand",
			upcasts: []eventmap.UpcastSpec{{Event: "SingleEvent"}},
			wantErr: "at least 2 discovered versions",
		},
		{
			name:    "unknown source version",
			upcasts: []eventmap.UpcastSpec{{Event: "OrderPlaced", FromVersion: 9, ToVersion: 10}},
			wantErr: "unknown source version",
		},
		{
			name:    "unknown target version",
			upcasts: []eventmap.UpcastSpec{{Event: "OrderPlaced", FromVersion: 1, ToVersion: 9}},
			wantErr: "unknown target version",
		},
		{
			name: "duplicate exact step",
			upcasts: []eventmap.UpcastSpec{
				{Event: "OrderPlaced", FromVersion: 1, ToVersion: 2},
				{Event: "OrderPlaced", FromVersion: 1, ToVersion: 2},
			},
			wantErr: "duplicate upcast step",
		},
		{
			name: "conflicting outgoing steps",
			upcasts: []eventmap.UpcastSpec{
				{Event: "OrderPlaced", FromVersion: 1, ToVersion: 2},
				{Event: "OrderPlaced", FromVersion: 1, ToVersion: 3},
			},
			wantErr: "conflicting upcast steps",
		},
		{
			name:    "invalid descending version",
			upcasts: []eventmap.UpcastSpec{{Event: "OrderPlaced", FromVersion: 2, ToVersion: 1}},
			wantErr: "must be greater than",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			gen := eventmap.NewGenerator(&eventmap.Config{
				InputDir:    eventsDir,
				OutputDir:   outDir,
				OutputFile:  "event_mapping.gen.go",
				PackageName: "generated",
				ModulePath:  "example.com/upcasttest/events",
				Upcasts:     tc.upcasts,
			})
			if err := gen.Discover(); err != nil {
				t.Fatalf("Discover: %v", err)
			}
			err := gen.Generate()
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("Generate() err = %v, want substring %q", err, tc.wantErr)
			}
		})
	}
}

func TestGenerate_UpcastMultiHopAndDeterminism(t *testing.T) {
	t.Parallel()

	modRoot, eventsDir, outDir := setupVersionedEventsFixture(t, true, true)
	cfg := eventmap.Config{
		InputDir:    eventsDir,
		OutputDir:   outDir,
		OutputFile:  "event_mapping.gen.go",
		PackageName: "generated",
		ModulePath:  "example.com/upcasttest/events",
		Upcasts:     []eventmap.UpcastSpec{{Event: "OrderPlaced"}},
	}

	gen1 := eventmap.NewGenerator(&cfg)
	if err := gen1.Discover(); err != nil {
		t.Fatalf("Discover 1: %v", err)
	}
	if err := gen1.Generate(); err != nil {
		t.Fatalf("Generate 1: %v", err)
	}
	firstBytes, err := os.ReadFile(filepath.Join(outDir, "event_mapping.gen.go"))
	if err != nil {
		t.Fatalf("read first gen: %v", err)
	}

	// Second generation must be byte-identical.
	gen2 := eventmap.NewGenerator(&cfg)
	if err := gen2.Discover(); err != nil {
		t.Fatalf("Discover 2: %v", err)
	}
	if err := gen2.Generate(); err != nil {
		t.Fatalf("Generate 2: %v", err)
	}
	secondBytes, err := os.ReadFile(filepath.Join(outDir, "event_mapping.gen.go"))
	if err != nil {
		t.Fatalf("read second gen: %v", err)
	}
	if !bytes.Equal(firstBytes, secondBytes) {
		t.Fatal("expected deterministic byte-identical output across repeated Generate() calls")
	}

	// Add behavioral test exercising v1 -> v2 -> v3 chain, error propagation, nil receiver, and un-upcasted SingleEvent.
	writeFile(t, filepath.Join(outDir, "upcast_behavior_test.go"), `package generated

import (
	"errors"
	"strings"
	"testing"
	"time"
	"uuid"

	"eventsalsa.dev/store"

	v1 "example.com/upcasttest/events/v1"
	v2 "example.com/upcasttest/events/v2"
	v3 "example.com/upcasttest/events/v3"
)

func TestMultiHopUpcastBehavior(t *testing.T) {
	dec, err := NewDecoder(Upcasters{
		OrderPlacedV1ToV2: func(e v1.OrderPlaced) (v2.OrderPlaced, error) {
			return v2.OrderPlaced{OrderID: e.OrderID, Email: e.Email, Currency: "USD"}, nil
		},
		OrderPlacedV2ToV3: func(e v2.OrderPlaced) (v3.OrderPlaced, error) {
			return v3.OrderPlaced{OrderID: e.OrderID, Email: e.Email, Currency: e.Currency, CostCenter: "GENERAL"}, nil
		},
	})
	if err != nil {
		t.Fatalf("NewDecoder: %v", err)
	}

	peV1 := store.PersistedEvent{
		CreatedAt:    time.Now(),
		StreamType:   "Order",
		StreamID:     "ord-1",
		EventID:      uuid.New(),
		EventType:    "OrderPlaced",
		EventVersion: 1,
		Payload:      []byte(`+"`{\"order_id\":\"ord-1\",\"email\":\"a@b.test\"}`"+`),
		Metadata:     []byte("{}"),
	}

	got, err := DecodeWith[v3.OrderPlaced](dec, peV1)
	if err != nil {
		t.Fatalf("DecodeWith v3 from v1: %v", err)
	}
	if got.OrderID != "ord-1" || got.Email != "a@b.test" || got.Currency != "USD" || got.CostCenter != "GENERAL" {
		t.Fatalf("unexpected v3: %+v", got)
	}

	batch, err := DecodeEventsWith[v3.OrderPlaced](dec, []store.PersistedEvent{peV1})
	if err != nil || len(batch) != 1 || batch[0] != got {
		t.Fatalf("DecodeEventsWith: got (%+v, %v)", batch, err)
	}

	if _, err := FromESEvent(peV1); err == nil {
		t.Fatal("expected FromESEvent to fail closed on v1")
	}
	if _, err := FromESEventAs[v1.OrderPlaced](peV1); err == nil {
		t.Fatal("expected FromESEventAs to fail closed on v1")
	}
	if _, err := FromOrderPlacedV1(peV1); err == nil || !strings.Contains(err.Error(), "requires upcasting") {
		t.Fatalf("expected FromOrderPlacedV1 to fail closed requiring upcasting, got %v", err)
	}

	var nilDec *Decoder
	if _, err := nilDec.Decode(peV1); err == nil {
		t.Fatal("expected nil Decoder.Decode to return error")
	}
	if _, err := DecodeWith[v3.OrderPlaced](nilDec, peV1); err == nil {
		t.Fatal("expected nil DecodeWith to return error")
	}
	if _, err := DecodeEventsWith[v3.OrderPlaced](nilDec, []store.PersistedEvent{peV1}); err == nil {
		t.Fatal("expected nil DecodeEventsWith to return error")
	}

	// Upcast error propagates cleanly.
	boom := errors.New("upcast boom")
	errDec, err := NewDecoder(Upcasters{
		OrderPlacedV1ToV2: func(_ v1.OrderPlaced) (v2.OrderPlaced, error) { return v2.OrderPlaced{}, boom },
		OrderPlacedV2ToV3: func(e v2.OrderPlaced) (v3.OrderPlaced, error) { return v3.OrderPlaced{}, nil },
	})
	if err != nil {
		t.Fatalf("NewDecoder errDec: %v", err)
	}
	if _, err := errDec.Decode(peV1); !errors.Is(err, boom) {
		t.Fatalf("expected wrapped boom error, got %v", err)
	}

	// Single-version event decodes directly without upcasters.
	singlePE := store.PersistedEvent{
		EventID: uuid.New(), EventType: "SingleEvent", EventVersion: 1,
		Payload: []byte(`+"`{\"id\":\"s-1\"}`"+`), Metadata: []byte("{}"),
	}
	se, err := DecodeWith[v1.SingleEvent](dec, singlePE)
	if err != nil || se.ID != "s-1" {
		t.Fatalf("SingleEvent decode: got (%+v, %v)", se, err)
	}
	seFromV, err := FromSingleEventV1(singlePE)
	if err != nil || seFromV.ID != "s-1" {
		t.Fatalf("FromSingleEventV1: got (%+v, %v)", seFromV, err)
	}
}
`)
	runGeneratedGoTest(t, modRoot)
}

func TestGenerate_UpcastNonConsecutiveGap(t *testing.T) {
	t.Parallel()

	modRoot, eventsDir, outDir := setupVersionedEventsFixture(t, false, true)
	gen := eventmap.NewGenerator(&eventmap.Config{
		InputDir:    eventsDir,
		OutputDir:   outDir,
		OutputFile:  "event_mapping.gen.go",
		PackageName: "generated",
		ModulePath:  "example.com/upcasttest/events",
		Upcasts:     []eventmap.UpcastSpec{{Event: "OrderPlaced"}},
	})
	if err := gen.Discover(); err != nil {
		t.Fatalf("Discover: %v", err)
	}
	if err := gen.Generate(); err != nil {
		t.Fatalf("Generate: %v", err)
	}
	code, err := os.ReadFile(filepath.Join(outDir, "event_mapping.gen.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(code), "OrderPlacedV1ToV3 func(") {
		t.Fatalf("expected direct V1ToV3 hook for non-consecutive versions, got:\n%s", string(code))
	}
	runGeneratedGoTest(t, modRoot)
}

func TestGenerate_UpcastCombinedWithCustom_DecryptBeforeUpcast(t *testing.T) {
	t.Parallel()

	modRoot, eventsDir, outDir := setupVersionedEventsFixture(t, true, false)
	gen := eventmap.NewGenerator(&eventmap.Config{
		InputDir:    eventsDir,
		OutputDir:   outDir,
		OutputFile:  "event_mapping.gen.go",
		PackageName: "generated",
		ModulePath:  "example.com/upcasttest/events",
		CustomFields: []eventmap.CustomFieldSpec{
			{Event: "OrderPlaced", Version: 1, Field: "Email"},
			{Event: "OrderPlaced", Version: 2, Field: "Email"},
		},
		Upcasts: []eventmap.UpcastSpec{
			{Event: "OrderPlaced", FromVersion: 1, ToVersion: 2},
		},
	})
	if err := gen.Discover(); err != nil {
		t.Fatalf("Discover: %v", err)
	}
	if err := gen.Generate(); err != nil {
		t.Fatalf("Generate: %v", err)
	}

	writeFile(t, filepath.Join(outDir, "decrypt_before_upcast_test.go"), `package generated

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"uuid"

	"eventsalsa.dev/store"

	v1 "example.com/upcasttest/events/v1"
	v2 "example.com/upcasttest/events/v2"
)

func TestDecryptBeforeUpcast(t *testing.T) {
	var order []string
	codec, err := NewCodec(CustomCodecs[struct{}]{
		OrderPlacedV1Email: FieldCodec[struct{}, v1.OrderPlaced, string]{
			Encode: func(_ context.Context, _ struct{}, _, _ string, _ v1.OrderPlaced, val string) (json.RawMessage, error) {
				return json.Marshal("ENC:" + val)
			},
			Decode: func(_ context.Context, _ struct{}, _ store.PersistedEvent, raw json.RawMessage) (string, error) {
				order = append(order, "decrypt-v1")
				var s string
				if err := json.Unmarshal(raw, &s); err != nil {
					return "", err
				}
				return strings.TrimPrefix(s, "ENC:"), nil
			},
		},
		OrderPlacedV2Email: FieldCodec[struct{}, v2.OrderPlaced, string]{
			Encode: func(_ context.Context, _ struct{}, _, _ string, _ v2.OrderPlaced, val string) (json.RawMessage, error) {
				return json.Marshal("ENC:" + val)
			},
			Decode: func(_ context.Context, _ struct{}, _ store.PersistedEvent, raw json.RawMessage) (string, error) {
				order = append(order, "decrypt-v2")
				var s string
				if err := json.Unmarshal(raw, &s); err != nil {
					return "", err
				}
				return strings.TrimPrefix(s, "ENC:"), nil
			},
		},
	}, Upcasters{
		OrderPlacedV1ToV2: func(e v1.OrderPlaced) (v2.OrderPlaced, error) {
			order = append(order, "upcast-v1-v2")
			if strings.HasPrefix(e.Email, "ENC:") {
				t.Fatalf("expected plaintext email inside upcaster, got ciphertext %q", e.Email)
			}
			return v2.OrderPlaced{OrderID: e.OrderID, Email: e.Email, Currency: "EUR"}, nil
		},
	})
	if err != nil {
		t.Fatalf("NewCodec: %v", err)
	}

	ctx := context.Background()
	evV1, err := codec.Encode(ctx, struct{}{}, "Order", "ord-42", v1.OrderPlaced{OrderID: "ord-42", Email: "alice@example.com"})
	if err != nil {
		t.Fatalf("Encode v1: %v", err)
	}
	peV1 := store.PersistedEvent{
		StreamType: evV1.StreamType, StreamID: evV1.StreamID, EventType: evV1.EventType,
		EventVersion: evV1.EventVersion, EventID: uuid.New(), Payload: evV1.Payload, Metadata: evV1.Metadata,
	}

	got, err := DecodeAs[v2.OrderPlaced](ctx, codec, struct{}{}, peV1)
	if err != nil {
		t.Fatalf("DecodeAs v2: %v", err)
	}
	if got.Email != "alice@example.com" || got.Currency != "EUR" {
		t.Fatalf("unexpected decoded v2: %+v", got)
	}
	if strings.Join(order, ",") != "decrypt-v1,upcast-v1-v2" {
		t.Fatalf("unexpected execution order: %v", order)
	}
	if _, err := FromOrderPlacedV1(peV1); err == nil {
		t.Fatal("expected FromOrderPlacedV1 to fail closed on customized upcasted event")
	}
}
`)
	runGeneratedGoTest(t, modRoot)
}

func TestGenerate_UpcastUncustomizedSourceWithCustomTarget(t *testing.T) {
	t.Parallel()

	modRoot, eventsDir, outDir := setupVersionedEventsFixture(t, true, false)
	gen := eventmap.NewGenerator(&eventmap.Config{
		InputDir:    eventsDir,
		OutputDir:   outDir,
		OutputFile:  "event_mapping.gen.go",
		PackageName: "generated",
		ModulePath:  "example.com/upcasttest/events",
		CustomFields: []eventmap.CustomFieldSpec{
			{Event: "OrderPlaced", Version: 2, Field: "Email"},
		},
		Upcasts: []eventmap.UpcastSpec{
			{Event: "OrderPlaced", FromVersion: 1, ToVersion: 2},
		},
	})
	if err := gen.Discover(); err != nil {
		t.Fatalf("Discover: %v", err)
	}
	if err := gen.Generate(); err != nil {
		t.Fatalf("Generate: %v", err)
	}

	writeFile(t, filepath.Join(outDir, "uncustomized_upcast_source_test.go"), `package generated

import (
	"strings"
	"testing"
	"time"
	"uuid"

	"eventsalsa.dev/store"

	v1 "example.com/upcasttest/events/v1"
)

func TestUncustomizedUpcastSourceGuard(t *testing.T) {
	evV1, err := ToOrderPlacedV1("Order", "ord-1", v1.OrderPlaced{OrderID: "ord-1", Email: "a@b.test"})
	if err != nil {
		t.Fatalf("ToOrderPlacedV1 failed: %v", err)
	}
	peV1 := store.PersistedEvent{
		CreatedAt:    time.Now(),
		StreamType:   evV1.StreamType,
		StreamID:     evV1.StreamID,
		EventID:      uuid.New(),
		EventType:    evV1.EventType,
		EventVersion: evV1.EventVersion,
		Payload:      evV1.Payload,
		Metadata:     evV1.Metadata,
	}
	if _, err := FromOrderPlacedV1(peV1); err == nil || !strings.Contains(err.Error(), "requires upcasting") {
		t.Fatalf("FromOrderPlacedV1 err = %v, want substring %q", err, "requires upcasting")
	}

	peV2 := peV1
	peV2.EventVersion = 2
	if _, err := FromOrderPlacedV2(peV2); err == nil || !strings.Contains(err.Error(), "custom-encoded fields") {
		t.Fatalf("FromOrderPlacedV2 err = %v, want substring %q", err, "custom-encoded fields")
	}
}
`)
	runGeneratedGoTest(t, modRoot)
}
