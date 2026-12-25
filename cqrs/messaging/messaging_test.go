package messaging_test

import (
	"bytes"
	"errors"
	"testing"

	"eventsalsa.dev/cqrs/messaging"
)

func baseCommandEnvelope() messaging.Envelope {
	return messaging.Envelope{
		Kind:        messaging.KindCommand,
		Scope:       messaging.ScopeInternal,
		Type:        "ordering.place_order",
		BC:          "ordering",
		ContentType: messaging.ContentTypeJSON,
		Encryption:  messaging.EncryptionNone,
	}
}

func TestEnvelopeRoundTrip_CommandInternalJSONNone(t *testing.T) {
	// Case #1: optional causation omitted when empty.
	in := baseCommandEnvelope()
	meta := make(map[string]string)

	if err := in.ApplyToMap(meta); err != nil {
		t.Fatalf("ApplyToMap failed: %v", err)
	}
	for _, k := range []string{messaging.MetaTraceID, messaging.MetaCausationID, messaging.MetaEventID} {
		if _, exists := meta[k]; exists {
			t.Fatalf("expected optional key %q to be omitted when empty, got %q", k, meta[k])
		}
	}

	got, err := messaging.ParseFromMap(meta)
	if err != nil {
		t.Fatalf("ParseFromMap failed: %v", err)
	}
	if got != in {
		t.Fatalf("round-trip mismatch:\n got: %+v\nwant: %+v", got, in)
	}
}

func TestEnvelopeRoundTrip_EventContractProtobufWithCausation(t *testing.T) {
	// Case #2: event + contract + protobuf + causation fields.
	in := messaging.Envelope{
		Kind:        messaging.KindEvent,
		Scope:       messaging.ScopeContract,
		Type:        "ordering.order_placed.v1",
		BC:          "ordering",
		ContentType: messaging.ContentTypeProtobuf,
		TraceID:     "trace-123",
		CausationID: "cmd-456",
		EventID:     "evt-789",
		Encryption:  messaging.EncryptionNone,
	}
	meta := make(map[string]string)
	if err := in.ApplyToMap(meta); err != nil {
		t.Fatalf("ApplyToMap failed: %v", err)
	}

	got, err := messaging.ParseFromMap(meta)
	if err != nil {
		t.Fatalf("ParseFromMap failed: %v", err)
	}
	if got != in {
		t.Fatalf("round-trip mismatch:\n got: %+v\nwant: %+v", got, in)
	}
}

func TestEnvelopeRoundTrip_EncryptionEntity(t *testing.T) {
	// Case #3: entity encryption round-trip.
	in := baseCommandEnvelope()
	in.Encryption = messaging.EncryptionEntity
	in.Enc = messaging.EncryptionHeader{
		Version:    "1",
		Scope:      "patient",
		ScopeID:    "p-1",
		KeyVersion: 2,
	}
	meta := make(map[string]string)
	if err := in.ApplyToMap(meta); err != nil {
		t.Fatalf("ApplyToMap failed: %v", err)
	}
	if meta[messaging.MetaEncKeyVersion] != "2" {
		t.Fatalf("expected %s=%q, got %q", messaging.MetaEncKeyVersion, "2", meta[messaging.MetaEncKeyVersion])
	}

	got, err := messaging.ParseFromMap(meta)
	if err != nil {
		t.Fatalf("ParseFromMap failed: %v", err)
	}
	if got != in {
		t.Fatalf("round-trip mismatch:\n got: %+v\nwant: %+v", got, in)
	}
}

func TestEnvelopeRoundTrip_EncryptionBucket(t *testing.T) {
	// Case #4: bucket encryption round-trip.
	in := baseCommandEnvelope()
	in.Encryption = messaging.EncryptionBucket
	in.Enc = messaging.EncryptionHeader{
		Scope:      "outbox_day",
		ScopeID:    "2026-12-22",
		KeyVersion: 1,
	}
	meta := make(map[string]string)
	if err := in.ApplyToMap(meta); err != nil {
		t.Fatalf("ApplyToMap failed: %v", err)
	}

	got, err := messaging.ParseFromMap(meta)
	if err != nil {
		t.Fatalf("ParseFromMap failed: %v", err)
	}
	if got != in {
		t.Fatalf("round-trip mismatch:\n got: %+v\nwant: %+v", got, in)
	}
}

func TestEnvelopeRoundTrip_EncryptionTransit(t *testing.T) {
	// Case #5: transit encryption round-trip.
	in := baseCommandEnvelope()
	in.Encryption = messaging.EncryptionTransit
	in.Enc = messaging.EncryptionHeader{
		Version:    "1",
		KEKID:      "kms/key-2026-q4",
		WrappedDEK: "base64wrappeddek==",
	}
	meta := make(map[string]string)
	if err := in.ApplyToMap(meta); err != nil {
		t.Fatalf("ApplyToMap failed: %v", err)
	}

	got, err := messaging.ParseFromMap(meta)
	if err != nil {
		t.Fatalf("ParseFromMap failed: %v", err)
	}
	if got != in {
		t.Fatalf("round-trip mismatch:\n got: %+v\nwant: %+v", got, in)
	}
}

func TestParseFromMap_AbsentEncryptionRejected(t *testing.T) {
	// Case #6: absent eventsalsa_encryption is rejected with ErrInvalidEncryption.
	src := map[string]string{
		messaging.MetaKind:        string(messaging.KindEvent),
		messaging.MetaScope:       string(messaging.ScopeInternal),
		messaging.MetaType:        "billing.invoice_issued",
		messaging.MetaBC:          "billing",
		messaging.MetaContentType: string(messaging.ContentTypeJSON),
	}

	if _, err := messaging.ParseFromMap(src); !errors.Is(err, messaging.ErrInvalidEncryption) {
		t.Fatalf("expected ErrInvalidEncryption for absent %s, got %v", messaging.MetaEncryption, err)
	}
}

func TestUnrelatedKeysPreserved(t *testing.T) {
	// Case #7: unrelated caller metadata keys preserved untouched.
	meta := map[string]string{
		"custom_foo":          "bar",
		"eventsalsa_flow_key": "flow-42",
	}
	in := baseCommandEnvelope()
	in.TraceID = "tr-1"

	if err := in.ApplyToMap(meta); err != nil {
		t.Fatalf("ApplyToMap failed: %v", err)
	}
	if meta["custom_foo"] != "bar" || meta["eventsalsa_flow_key"] != "flow-42" {
		t.Fatalf("unrelated keys mutated by ApplyToMap: %v", meta)
	}

	if _, err := messaging.ParseFromMap(meta); err != nil {
		t.Fatalf("ParseFromMap failed: %v", err)
	}
	if meta["custom_foo"] != "bar" || meta["eventsalsa_flow_key"] != "flow-42" {
		t.Fatalf("unrelated keys mutated by ParseFromMap: %v", meta)
	}
}

func TestApplyToMap_ClearsStaleEncryptionAndCausationKeys(t *testing.T) {
	// Case #8: stale MetaEnc* keys removed when switching to EncryptionNone (and across modes).
	meta := map[string]string{
		"keep_me":                   "yes",
		messaging.MetaTraceID:       "old-trace",
		messaging.MetaCausationID:   "old-cause",
		messaging.MetaEventID:       "old-evt",
		messaging.MetaEncVersion:    "1",
		messaging.MetaEncScope:      "patient",
		messaging.MetaEncScopeID:    "p-1",
		messaging.MetaEncKeyVersion: "2",
		messaging.MetaEncKEKID:      "kek-1",
		messaging.MetaEncWrappedDEK: "wrapped",
	}

	plain := baseCommandEnvelope()
	if err := plain.ApplyToMap(meta); err != nil {
		t.Fatalf("ApplyToMap(none) failed: %v", err)
	}
	for _, k := range []string{
		messaging.MetaTraceID,
		messaging.MetaCausationID,
		messaging.MetaEventID,
		messaging.MetaEncVersion,
		messaging.MetaEncScope,
		messaging.MetaEncScopeID,
		messaging.MetaEncKeyVersion,
		messaging.MetaEncKEKID,
		messaging.MetaEncWrappedDEK,
	} {
		if _, exists := meta[k]; exists {
			t.Fatalf("expected stale key %q to be deleted, still present with %q", k, meta[k])
		}
	}
	if meta["keep_me"] != "yes" {
		t.Fatalf("unrelated key was lost: %v", meta)
	}

	// Switch entity -> transit and ensure entity keys are cleared.
	ent := baseCommandEnvelope()
	ent.Encryption = messaging.EncryptionEntity
	ent.Enc = messaging.EncryptionHeader{Version: "1", Scope: "patient", ScopeID: "p-1", KeyVersion: 3}
	if err := ent.ApplyToMap(meta); err != nil {
		t.Fatalf("ApplyToMap(entity) failed: %v", err)
	}

	transit := baseCommandEnvelope()
	transit.Encryption = messaging.EncryptionTransit
	transit.Enc = messaging.EncryptionHeader{KEKID: "kek-9", WrappedDEK: "dek-9"}
	if err := transit.ApplyToMap(meta); err != nil {
		t.Fatalf("ApplyToMap(transit) failed: %v", err)
	}
	for _, k := range []string{
		messaging.MetaEncVersion,
		messaging.MetaEncScope,
		messaging.MetaEncScopeID,
		messaging.MetaEncKeyVersion,
	} {
		if _, exists := meta[k]; exists {
			t.Fatalf("expected stale entity/version key %q to be deleted when switching to transit", k)
		}
	}

	// Switch transit -> bucket and ensure transit keys are cleared.
	bucket := baseCommandEnvelope()
	bucket.Encryption = messaging.EncryptionBucket
	bucket.Enc = messaging.EncryptionHeader{Scope: "outbox_day", ScopeID: "2026-12-22", KeyVersion: 1}
	if err := bucket.ApplyToMap(meta); err != nil {
		t.Fatalf("ApplyToMap(bucket) failed: %v", err)
	}
	for _, k := range []string{messaging.MetaEncKEKID, messaging.MetaEncWrappedDEK} {
		if _, exists := meta[k]; exists {
			t.Fatalf("expected stale transit key %q to be deleted when switching to bucket", k)
		}
	}
}

func TestApplyToMap_NilReturnsErrNilMetadata(t *testing.T) {
	// Case #9: nil destination map.
	err := baseCommandEnvelope().ApplyToMap(nil)
	if !errors.Is(err, messaging.ErrNilMetadata) {
		t.Fatalf("expected ErrNilMetadata, got %v", err)
	}
}

func TestValidate_InvalidEnums(t *testing.T) {
	// Case #10: invalid Kind, Scope, ContentType, EncryptionMode.
	tests := []struct {
		name   string
		mutate func(*messaging.Envelope)
		target error
	}{
		{"invalid kind", func(e *messaging.Envelope) { e.Kind = "query" }, messaging.ErrInvalidEnvelope},
		{"empty kind", func(e *messaging.Envelope) { e.Kind = "" }, messaging.ErrInvalidEnvelope},
		{"invalid scope", func(e *messaging.Envelope) { e.Scope = "external" }, messaging.ErrInvalidEnvelope},
		{"empty scope", func(e *messaging.Envelope) { e.Scope = "" }, messaging.ErrInvalidEnvelope},
		{
			"invalid content type",
			func(e *messaging.Envelope) { e.ContentType = "application/xml" },
			messaging.ErrInvalidEnvelope,
		},
		{
			"invalid encryption mode",
			func(e *messaging.Envelope) { e.Encryption = "rot13" },
			messaging.ErrInvalidEncryption,
		},
		{
			"empty encryption mode",
			func(e *messaging.Envelope) { e.Encryption = "" },
			messaging.ErrInvalidEncryption,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			env := baseCommandEnvelope()
			tc.mutate(&env)
			err := env.Validate()
			if !errors.Is(err, tc.target) {
				t.Fatalf("expected %v, got %v", tc.target, err)
			}
			// ApplyToMap must fail without mutating dst.
			dst := map[string]string{"untouched": "1"}
			if err := env.ApplyToMap(dst); !errors.Is(err, tc.target) {
				t.Fatalf("ApplyToMap expected %v, got %v", tc.target, err)
			}
			if len(dst) != 1 || dst["untouched"] != "1" {
				t.Fatalf("ApplyToMap mutated dst on error: %v", dst)
			}
		})
	}
}

func TestValidate_RequiredFieldsAndWhitespaceIDs(t *testing.T) {
	// Case #11: empty or whitespace-only Type, BC, ContentType (plus whitespace-only optional IDs).
	tests := []struct {
		name   string
		mutate func(*messaging.Envelope)
	}{
		{"empty type", func(e *messaging.Envelope) { e.Type = "" }},
		{"whitespace type", func(e *messaging.Envelope) { e.Type = "   \t" }},
		{"empty bc", func(e *messaging.Envelope) { e.BC = "" }},
		{"whitespace bc", func(e *messaging.Envelope) { e.BC = " \n " }},
		{"empty content type", func(e *messaging.Envelope) { e.ContentType = "" }},
		{"whitespace content type", func(e *messaging.Envelope) { e.ContentType = "   " }},
		{"whitespace trace id", func(e *messaging.Envelope) { e.TraceID = "  " }},
		{"whitespace causation id", func(e *messaging.Envelope) { e.CausationID = "\t" }},
		{"whitespace event id", func(e *messaging.Envelope) { e.EventID = " " }},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			env := baseCommandEnvelope()
			tc.mutate(&env)
			if err := env.Validate(); !errors.Is(err, messaging.ErrInvalidEnvelope) {
				t.Fatalf("expected ErrInvalidEnvelope, got %v", err)
			}
		})
	}
}

func TestEncryptionValidation_EntityAndBucket(t *testing.T) {
	// Case #12: entity/bucket missing Scope/ScopeID, or KeyVersion <= 0 / non-numeric / "01".
	for _, mode := range []messaging.EncryptionMode{messaging.EncryptionEntity, messaging.EncryptionBucket} {
		structCases := []struct {
			name string
			enc  messaging.EncryptionHeader
		}{
			{"missing scope", messaging.EncryptionHeader{ScopeID: "id-1", KeyVersion: 1}},
			{"whitespace scope", messaging.EncryptionHeader{Scope: "  ", ScopeID: "id-1", KeyVersion: 1}},
			{"missing scope_id", messaging.EncryptionHeader{Scope: "s", KeyVersion: 1}},
			{"whitespace scope_id", messaging.EncryptionHeader{Scope: "s", ScopeID: "\t", KeyVersion: 1}},
			{"zero key version", messaging.EncryptionHeader{Scope: "s", ScopeID: "id-1", KeyVersion: 0}},
			{"negative key version", messaging.EncryptionHeader{Scope: "s", ScopeID: "id-1", KeyVersion: -3}},
			{"whitespace version", messaging.EncryptionHeader{Version: "  ", Scope: "s", ScopeID: "id-1", KeyVersion: 1}},
			{"stray kek_id", messaging.EncryptionHeader{Scope: "s", ScopeID: "id-1", KeyVersion: 1, KEKID: "k"}},
			{
				"stray wrapped_dek",
				messaging.EncryptionHeader{Scope: "s", ScopeID: "id-1", KeyVersion: 1, WrappedDEK: "w"},
			},
		}
		for _, tc := range structCases {
			t.Run(string(mode)+"/struct/"+tc.name, func(t *testing.T) {
				env := baseCommandEnvelope()
				env.Encryption = mode
				env.Enc = tc.enc
				if err := env.Validate(); !errors.Is(err, messaging.ErrInvalidEncryption) {
					t.Fatalf("expected ErrInvalidEncryption, got %v", err)
				}
			})
		}

		kvCases := []struct {
			name  string
			value string
			omit  bool
		}{
			{"missing", "", true},
			{"empty", "", false},
			{"zero", "0", false},
			{"leading zero", "01", false},
			{"double zero", "00", false},
			{"negative", "-1", false},
			{"plus sign", "+1", false},
			{"alpha", "abc", false},
			{"whitespace padded", " 1 ", false},
			{"decimal", "1.0", false},
		}
		for _, tc := range kvCases {
			t.Run(string(mode)+"/map_kv/"+tc.name, func(t *testing.T) {
				src := map[string]string{
					messaging.MetaKind:        string(messaging.KindCommand),
					messaging.MetaScope:       string(messaging.ScopeInternal),
					messaging.MetaType:        "ordering.place_order",
					messaging.MetaBC:          "ordering",
					messaging.MetaContentType: string(messaging.ContentTypeJSON),
					messaging.MetaEncryption:  string(mode),
					messaging.MetaEncScope:    "patient",
					messaging.MetaEncScopeID:  "p-1",
				}
				if !tc.omit {
					src[messaging.MetaEncKeyVersion] = tc.value
				}
				if _, err := messaging.ParseFromMap(src); !errors.Is(err, messaging.ErrInvalidEncryption) {
					t.Fatalf("expected ErrInvalidEncryption for kv=%q (omit=%v), got %v", tc.value, tc.omit, err)
				}
			})
		}

		t.Run(string(mode)+"/map_stray_transit", func(t *testing.T) {
			src := map[string]string{
				messaging.MetaKind:          string(messaging.KindCommand),
				messaging.MetaScope:         string(messaging.ScopeInternal),
				messaging.MetaType:          "ordering.place_order",
				messaging.MetaBC:            "ordering",
				messaging.MetaContentType:   string(messaging.ContentTypeJSON),
				messaging.MetaEncryption:    string(mode),
				messaging.MetaEncScope:      "patient",
				messaging.MetaEncScopeID:    "p-1",
				messaging.MetaEncKeyVersion: "1",
				messaging.MetaEncKEKID:      "unexpected",
			}
			if _, err := messaging.ParseFromMap(src); !errors.Is(err, messaging.ErrInvalidEncryption) {
				t.Fatalf("expected ErrInvalidEncryption, got %v", err)
			}
		})
	}
}

func TestEncryptionValidation_Transit(t *testing.T) {
	// Case #13: transit missing KEKID or WrappedDEK (plus stray entity/bucket fields).
	structCases := []struct {
		name string
		enc  messaging.EncryptionHeader
	}{
		{"missing kek_id", messaging.EncryptionHeader{WrappedDEK: "dek"}},
		{"whitespace kek_id", messaging.EncryptionHeader{KEKID: "  ", WrappedDEK: "dek"}},
		{"missing wrapped_dek", messaging.EncryptionHeader{KEKID: "kek"}},
		{"whitespace wrapped_dek", messaging.EncryptionHeader{KEKID: "kek", WrappedDEK: "\n"}},
		{"stray scope", messaging.EncryptionHeader{KEKID: "kek", WrappedDEK: "dek", Scope: "patient"}},
		{"stray scope_id", messaging.EncryptionHeader{KEKID: "kek", WrappedDEK: "dek", ScopeID: "p-1"}},
		{"stray key_version", messaging.EncryptionHeader{KEKID: "kek", WrappedDEK: "dek", KeyVersion: 1}},
	}
	for _, tc := range structCases {
		t.Run("struct/"+tc.name, func(t *testing.T) {
			env := baseCommandEnvelope()
			env.Encryption = messaging.EncryptionTransit
			env.Enc = tc.enc
			if err := env.Validate(); !errors.Is(err, messaging.ErrInvalidEncryption) {
				t.Fatalf("expected ErrInvalidEncryption, got %v", err)
			}
		})
	}

	t.Run("map_stray_stateful", func(t *testing.T) {
		src := map[string]string{
			messaging.MetaKind:          string(messaging.KindCommand),
			messaging.MetaScope:         string(messaging.ScopeInternal),
			messaging.MetaType:          "ordering.place_order",
			messaging.MetaBC:            "ordering",
			messaging.MetaContentType:   string(messaging.ContentTypeJSON),
			messaging.MetaEncryption:    string(messaging.EncryptionTransit),
			messaging.MetaEncKEKID:      "kek-1",
			messaging.MetaEncWrappedDEK: "dek-1",
			messaging.MetaEncScope:      "patient",
		}
		if _, err := messaging.ParseFromMap(src); !errors.Is(err, messaging.ErrInvalidEncryption) {
			t.Fatalf("expected ErrInvalidEncryption, got %v", err)
		}
	})
}

func TestEncryptionValidation_NoneRejectsStrayEncFields(t *testing.T) {
	// Case #14: EncryptionNone with stray Enc fields in struct or map.
	structCases := []struct {
		name string
		enc  messaging.EncryptionHeader
	}{
		{"version", messaging.EncryptionHeader{Version: "1"}},
		{"scope", messaging.EncryptionHeader{Scope: "patient"}},
		{"scope_id", messaging.EncryptionHeader{ScopeID: "p-1"}},
		{"key_version", messaging.EncryptionHeader{KeyVersion: 1}},
		{"kek_id", messaging.EncryptionHeader{KEKID: "kek"}},
		{"wrapped_dek", messaging.EncryptionHeader{WrappedDEK: "dek"}},
	}
	for _, tc := range structCases {
		t.Run("struct/"+tc.name, func(t *testing.T) {
			env := baseCommandEnvelope()
			env.Enc = tc.enc
			if err := env.Validate(); !errors.Is(err, messaging.ErrInvalidEncryption) {
				t.Fatalf("expected ErrInvalidEncryption, got %v", err)
			}
		})
	}

	for _, key := range []string{
		messaging.MetaEncVersion,
		messaging.MetaEncScope,
		messaging.MetaEncScopeID,
		messaging.MetaEncKeyVersion,
		messaging.MetaEncKEKID,
		messaging.MetaEncWrappedDEK,
	} {
		t.Run("map/"+key, func(t *testing.T) {
			src := map[string]string{
				messaging.MetaKind:        string(messaging.KindCommand),
				messaging.MetaScope:       string(messaging.ScopeInternal),
				messaging.MetaType:        "ordering.place_order",
				messaging.MetaBC:          "ordering",
				messaging.MetaContentType: string(messaging.ContentTypeJSON),
				messaging.MetaEncryption:  string(messaging.EncryptionNone),
				key:                       "stray",
			}
			if _, err := messaging.ParseFromMap(src); !errors.Is(err, messaging.ErrInvalidEncryption) {
				t.Fatalf("expected ErrInvalidEncryption for stray %q, got %v", key, err)
			}
		})

		// Absent MetaEncryption combined with any stray encryption key is also rejected with ErrInvalidEncryption.
		t.Run("map_absent_encryption/"+key, func(t *testing.T) {
			src := map[string]string{
				messaging.MetaKind:        string(messaging.KindCommand),
				messaging.MetaScope:       string(messaging.ScopeInternal),
				messaging.MetaType:        "ordering.place_order",
				messaging.MetaBC:          "ordering",
				messaging.MetaContentType: string(messaging.ContentTypeJSON),
				key:                       "",
			}
			if _, err := messaging.ParseFromMap(src); !errors.Is(err, messaging.ErrInvalidEncryption) {
				t.Fatalf("expected ErrInvalidEncryption for missing %s with stray %q, got %v", messaging.MetaEncryption, key, err)
			}
		})
	}
}

func TestParseFromMap_ExplicitEmptyEncryptionRejected(t *testing.T) {
	src := map[string]string{
		messaging.MetaKind:        string(messaging.KindCommand),
		messaging.MetaScope:       string(messaging.ScopeInternal),
		messaging.MetaType:        "ordering.place_order",
		messaging.MetaBC:          "ordering",
		messaging.MetaContentType: string(messaging.ContentTypeJSON),
		messaging.MetaEncryption:  "",
	}
	if _, err := messaging.ParseFromMap(src); !errors.Is(err, messaging.ErrInvalidEncryption) {
		t.Fatalf("expected ErrInvalidEncryption for explicit empty mode, got %v", err)
	}
}

func TestBuildAAD_Deterministic(t *testing.T) {
	// Case #15: deterministic canonical bytes.
	first, err := messaging.BuildAAD("uuid-1", "ordering.place_order", "ordering")
	if err != nil {
		t.Fatalf("BuildAAD failed: %v", err)
	}
	second, err := messaging.BuildAAD("uuid-1", "ordering.place_order", "ordering")
	if err != nil {
		t.Fatalf("BuildAAD failed: %v", err)
	}
	if !bytes.Equal(first, second) {
		t.Fatalf("BuildAAD not deterministic: %q vs %q", first, second)
	}
	want := []byte("es1:6:uuid-1:20:ordering.place_order:8:ordering")
	if !bytes.Equal(first, want) {
		t.Fatalf("BuildAAD unexpected encoding:\n got: %q\nwant: %q", first, want)
	}
}

func TestBuildAAD_CollisionSafe(t *testing.T) {
	// Case #16: length-prefixed framing prevents delimiter collisions.
	a, err := messaging.BuildAAD("a:b", "c", "d")
	if err != nil {
		t.Fatalf("BuildAAD(a:b, c, d) failed: %v", err)
	}
	b, err := messaging.BuildAAD("a", "b:c", "d")
	if err != nil {
		t.Fatalf("BuildAAD(a, b:c, d) failed: %v", err)
	}
	if bytes.Equal(a, b) {
		t.Fatalf("BuildAAD collision detected: %q == %q", a, b)
	}
}

func TestBuildAAD_InvalidInputs(t *testing.T) {
	// Case #17: empty or whitespace-only inputs return ErrInvalidAADInput.
	cases := []struct {
		name          string
		uuid, typ, bc string
	}{
		{"empty uuid", "", "t", "bc"},
		{"whitespace uuid", "  \t", "t", "bc"},
		{"empty type", "id", "", "bc"},
		{"whitespace type", "id", "\n", "bc"},
		{"empty bc", "id", "t", ""},
		{"whitespace bc", "id", "t", "   "},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := messaging.BuildAAD(tc.uuid, tc.typ, tc.bc); !errors.Is(err, messaging.ErrInvalidAADInput) {
				t.Fatalf("expected ErrInvalidAADInput, got %v", err)
			}
		})
	}
}

func TestParseFromMap_NilReturnsError(t *testing.T) {
	// Case #18: nil source map returns clean error with no panic.
	if _, err := messaging.ParseFromMap(nil); !errors.Is(err, messaging.ErrNilMetadata) {
		t.Fatalf("expected ErrNilMetadata, got %v", err)
	}
}
