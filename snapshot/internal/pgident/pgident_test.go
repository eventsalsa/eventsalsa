package pgident_test

import (
	"testing"

	"eventsalsa.dev/snapshot/internal/pgident"
)

func TestParseTable_Valid(t *testing.T) {
	tests := []struct {
		raw        string
		wantSchema string
		wantName   string
		wantQual   string
	}{
		{
			raw:      "snapshots",
			wantName: "snapshots",
			wantQual: "snapshots",
		},
		{
			raw:        "app.snapshots",
			wantSchema: "app",
			wantName:   "snapshots",
			wantQual:   "app.snapshots",
		},
		{
			raw:        "  app . snapshots  ",
			wantSchema: "app",
			wantName:   "snapshots",
			wantQual:   "app.snapshots",
		},
		{
			raw:      "my-snapshots",
			wantName: `"my-snapshots"`,
			wantQual: `"my-snapshots"`,
		},
		{
			raw:        "my-schema.my-snapshots",
			wantSchema: `"my-schema"`,
			wantName:   `"my-snapshots"`,
			wantQual:   `"my-schema"."my-snapshots"`,
		},
		{
			raw:      `"my-snapshots"`,
			wantName: `"my-snapshots"`,
			wantQual: `"my-snapshots"`,
		},
		{
			raw:        `"my.schema"."snap-shot"`,
			wantSchema: `"my.schema"`,
			wantName:   `"snap-shot"`,
			wantQual:   `"my.schema"."snap-shot"`,
		},
		{
			raw:        `app."my""table"`,
			wantSchema: "app",
			wantName:   `"my""table"`,
			wantQual:   `app."my""table"`,
		},
		{
			raw:      "a; DROP TABLE snapshots",
			wantName: `"a; DROP TABLE snapshots"`,
			wantQual: `"a; DROP TABLE snapshots"`,
		},
		{
			raw:      "123_snapshots",
			wantName: `"123_snapshots"`,
			wantQual: `"123_snapshots"`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.raw, func(t *testing.T) {
			got, err := pgident.ParseTable(tc.raw)
			if err != nil {
				t.Fatalf("ParseTable(%q) returned unexpected error: %v", tc.raw, err)
			}
			if got.Schema != tc.wantSchema {
				t.Errorf("Schema = %q, want %q", got.Schema, tc.wantSchema)
			}
			if got.Name != tc.wantName {
				t.Errorf("Name = %q, want %q", got.Name, tc.wantName)
			}
			if got.Qualified() != tc.wantQual {
				t.Errorf("Qualified() = %q, want %q", got.Qualified(), tc.wantQual)
			}
		})
	}
}

func TestParseTable_Invalid(t *testing.T) {
	badInputs := []string{
		"",
		"   ",
		".snapshots",
		"app.",
		".",
		"a.b.c",
		`""`,
		`app."snapshots`,
		`foo"bar`,
		`"foo"bar"`,
		`"a"x`,
		"bad\x00name",
		`"bad` + "\x00" + `name"`,
	}

	for _, raw := range badInputs {
		t.Run(raw, func(t *testing.T) {
			if got, err := pgident.ParseTable(raw); err == nil {
				t.Fatalf("ParseTable(%q) = %+v, want error", raw, got)
			}
		})
	}
}
