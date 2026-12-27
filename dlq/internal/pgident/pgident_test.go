package pgident_test

import (
	"errors"
	"strings"
	"testing"

	"eventsalsa.dev/dlq"
	"eventsalsa.dev/dlq/internal/pgident"
)

func TestParseTable_Valid(t *testing.T) {
	max63 := strings.Repeat("a", pgident.MaxBytes)
	tests := []struct {
		raw        string
		wantSchema string
		wantName   string
		wantQual   string
	}{
		{"dlq_entries", "", "dlq_entries", "dlq_entries"},
		{"_leading_underscore_1", "", "_leading_underscore_1", "_leading_underscore_1"},
		{"billing.dlq_entries", "billing", "dlq_entries", "billing.dlq_entries"},
		{max63 + "." + max63, max63, max63, max63 + "." + max63},
	}
	for _, tc := range tests {
		got, err := pgident.ParseTable(tc.raw)
		if err != nil {
			t.Errorf("ParseTable(%q) unexpected error: %v", tc.raw, err)
			continue
		}
		if got.Schema != tc.wantSchema || got.Name != tc.wantName || got.Qualified() != tc.wantQual {
			t.Errorf("ParseTable(%q) = %+v (qual=%q), want (%q, %q, %q)",
				tc.raw, got, got.Qualified(), tc.wantSchema, tc.wantName, tc.wantQual)
		}
	}
}

func TestParseTable_Invalid(t *testing.T) {
	bad := []string{
		"",
		" ",
		".tbl",
		"schema.",
		"a.b.c",
		"a..b",
		strings.Repeat("a", 64),
		strings.Repeat("s", 64) + ".tbl",
		"schema." + strings.Repeat("t", 64),
		"dlq; DROP TABLE users;--",
		`dlq" OR 1=1--`,
		"dlq'",
		"dlq\nSELECT 1",
		"dlq/*c*/",
		"dlq\x00",
		"123abc",
		"foo-bar",
		"foo bar",
		"$tag$",
		strings.Repeat("a", 62) + "é", // 64 bytes UTF-8
	}
	for _, raw := range bad {
		if _, err := pgident.ParseTable(raw); !errors.Is(err, dlq.ErrInvalidTableName) {
			t.Errorf("ParseTable(%q) error = %v, want %v", raw, err, dlq.ErrInvalidTableName)
		}
	}
}

func TestFit_LengthAndDeterminism(t *testing.T) {
	short, err := pgident.Fit("idx_", "dlq_entries", "_queue_idempotency")
	if err != nil {
		t.Fatalf("Fit(short) error = %v", err)
	}
	if short != "idx_dlq_entries_queue_idempotency" {
		t.Errorf("Fit(short) = %q", short)
	}

	baseA := strings.Repeat("a", 60) + "111"
	baseB := strings.Repeat("a", 60) + "222"
	fitA, err := pgident.Fit("idx_", baseA, "_queue_idempotency")
	if err != nil {
		t.Fatalf("Fit(baseA) error = %v", err)
	}
	fitB, err := pgident.Fit("idx_", baseB, "_queue_idempotency")
	if err != nil {
		t.Fatalf("Fit(baseB) error = %v", err)
	}
	if len(fitA) > pgident.MaxBytes || len(fitB) > pgident.MaxBytes {
		t.Errorf("Fit exceeded %d bytes: len(A)=%d len(B)=%d", pgident.MaxBytes, len(fitA), len(fitB))
	}
	if fitA == fitB {
		t.Errorf("Fit collided for distinct inputs: %q", fitA)
	}
	fitA2, err := pgident.Fit("idx_", baseA, "_queue_idempotency")
	if err != nil {
		t.Fatalf("Fit(baseA repeat) error = %v", err)
	}
	if fitA != fitA2 {
		t.Errorf("Fit is not deterministic: %q != %q", fitA, fitA2)
	}

	if _, err := pgident.Fit(strings.Repeat("p", 40), "base", strings.Repeat("s", 30)); err == nil {
		t.Error("expected error when prefix+suffix leave no room for hash")
	}
}

func TestParseTable_RejectsReservedKeywords(t *testing.T) {
	cases := []string{
		"select",
		"SELECT",
		"order",
		"table",
		"user",
		"group",
		"where",
		"from",
		"default",
		"select.dlq_entries",
		"billing.order",
		"public.table",
	}
	for _, raw := range cases {
		if _, err := pgident.ParseTable(raw); !errors.Is(err, dlq.ErrInvalidTableName) {
			t.Errorf("ParseTable(%q) error = %v, want %v", raw, err, dlq.ErrInvalidTableName)
		}
	}
}
