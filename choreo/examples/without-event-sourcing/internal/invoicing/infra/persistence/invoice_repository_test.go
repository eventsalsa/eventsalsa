package persistence

import (
	"context"
	"errors"
	"strings"
	"testing"

	v1 "eventsalsa.dev/choreo/examples/without-event-sourcing/internal/invoicing/domain/events/v1"
	"eventsalsa.dev/encryption"
	"eventsalsa.dev/store"
)

func TestEventCodec_EnvelopeEncryptionAndCryptoShredding(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	crypto, err := NewLocalCryptoStore(nil)
	if err != nil {
		t.Fatalf("NewLocalCryptoStore: %v", err)
	}
	t.Cleanup(crypto.Close)

	codec, err := NewEventCodec(crypto)
	if err != nil {
		t.Fatalf("NewEventCodec: %v", err)
	}

	orig := v1.InvoiceIssued{
		InvoiceID:     "inv-enc-1",
		CustomerID:    "cust-enc-1",
		CustomerEmail: "alice@example.com",
		TaxID:         "TAX-123-456",
		TotalCents:    150000,
	}

	esEvent, err := codec.Encode(ctx, crypto, StreamType, orig.InvoiceID, orig)
	if err != nil {
		t.Fatalf("codec.Encode: %v", err)
	}
	wire := string(esEvent.Payload)
	if strings.Contains(wire, orig.CustomerEmail) {
		t.Fatalf("wire payload leaked plaintext customer_email: %s", wire)
	}
	if strings.Contains(wire, orig.TaxID) {
		t.Fatalf("wire payload leaked plaintext tax_id: %s", wire)
	}

	pe := store.PersistedEvent{
		EventID:      esEvent.EventID,
		StreamType:   esEvent.StreamType,
		StreamID:     esEvent.StreamID,
		EventType:    esEvent.EventType,
		EventVersion: esEvent.EventVersion,
		Payload:      esEvent.Payload,
		Metadata:     esEvent.Metadata,
	}

	decoded, err := DecodeAs[v1.InvoiceIssued](ctx, codec, crypto, pe)
	if err != nil {
		t.Fatalf("DecodeAs before erasure: %v", err)
	}
	if decoded != orig {
		t.Fatalf("decoded = %+v, want %+v", decoded, orig)
	}

	// Verify erasable per-invoice key crypto-shredding returns [REDACTED] and tombstones recreation.
	crypto.DestroyKeys(ScopeInvoiceEmail, orig.InvoiceID)
	if _, err := crypto.GetOrCreateKey(ctx, ScopeInvoiceEmail, orig.InvoiceID); !errors.Is(err, encryption.ErrKeyDestroyed) {
		t.Fatalf("GetOrCreateKey after DestroyKeys = %v, want ErrKeyDestroyed", err)
	}
	redacted, err := DecodeAs[v1.InvoiceIssued](ctx, codec, crypto, pe)
	if err != nil {
		t.Fatalf("DecodeAs after erasure: %v", err)
	}
	if redacted.CustomerEmail != RedactedValue {
		t.Fatalf("CustomerEmail after erasure = %q, want %q", redacted.CustomerEmail, RedactedValue)
	}
	if redacted.TaxID != orig.TaxID {
		t.Fatalf("TaxID = %q, want %q", redacted.TaxID, orig.TaxID)
	}

	// Verify rotatable customer tax_id key increments version cleanly and encrypts/decrypts new events under v2.
	rotated, err := crypto.RotateKey(ctx, ScopeCustomerTaxID, orig.CustomerID)
	if err != nil {
		t.Fatalf("RotateKey: %v", err)
	}
	if rotated.KeyVersion != 2 {
		t.Fatalf("rotated key version = %d, want 2", rotated.KeyVersion)
	}
	second := v1.InvoiceIssued{
		InvoiceID:     "inv-enc-2",
		CustomerID:    orig.CustomerID,
		CustomerEmail: "alice@example.com",
		TaxID:         "TAX-123-456",
		TotalCents:    5000,
	}
	esEvent2, err := codec.Encode(ctx, crypto, StreamType, second.InvoiceID, second)
	if err != nil {
		t.Fatalf("codec.Encode v2: %v", err)
	}
	pe2 := store.PersistedEvent{
		EventID:      esEvent2.EventID,
		StreamType:   esEvent2.StreamType,
		StreamID:     esEvent2.StreamID,
		EventType:    esEvent2.EventType,
		EventVersion: esEvent2.EventVersion,
		Payload:      esEvent2.Payload,
		Metadata:     esEvent2.Metadata,
	}
	decoded2, err := DecodeAs[v1.InvoiceIssued](ctx, codec, crypto, pe2)
	if err != nil {
		t.Fatalf("DecodeAs under rotated key: %v", err)
	}
	if decoded2 != second {
		t.Fatalf("decoded2 = %+v, want %+v", decoded2, second)
	}
}
