package postgres_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
	"uuid"

	"eventsalsa.dev/dlq"
	"eventsalsa.dev/dlq/postgres"
)

type unitSpyObserver struct {
	dlq.NoopObserver
}

// CFG-01
func TestNew_Defaults(t *testing.T) {
	cfg := postgres.DefaultConfig()
	if cfg.EntriesTable != postgres.DefaultEntriesTable {
		t.Errorf("EntriesTable = %q, want %q", cfg.EntriesTable, postgres.DefaultEntriesTable)
	}
	if cfg.ArchiveTable != postgres.DefaultArchiveTable {
		t.Errorf("ArchiveTable = %q, want %q", cfg.ArchiveTable, postgres.DefaultArchiveTable)
	}
	if cfg.LeaseDuration != 5*time.Minute {
		t.Errorf("LeaseDuration = %v, want 5m", cfg.LeaseDuration)
	}
	if cfg.FinalizeTimeout != 5*time.Second {
		t.Errorf("FinalizeTimeout = %v, want 5s", cfg.FinalizeTimeout)
	}
	if cfg.Observer == nil {
		t.Error("Observer is nil, want default NoopObserver")
	}
	if cfg.Clock == nil {
		t.Error("Clock is nil")
	}
	if cfg.IDGen == nil {
		t.Error("IDGen is nil")
	}
	if _, err := postgres.New(); err != nil {
		t.Fatalf("New() error = %v", err)
	}
}

// CFG-02
func TestNew_OptionValidation(t *testing.T) {
	var typedNilObs *unitSpyObserver

	tests := []struct {
		name    string
		opts    []postgres.Option
		wantErr error
	}{
		{"zero lease", []postgres.Option{postgres.WithLeaseDuration(0)}, dlq.ErrInvalidOption},
		{"negative lease", []postgres.Option{postgres.WithLeaseDuration(-time.Second)}, dlq.ErrInvalidOption},
		{"zero finalize timeout", []postgres.Option{postgres.WithFinalizeTimeout(0)}, dlq.ErrInvalidOption},
		{"negative finalize timeout", []postgres.Option{postgres.WithFinalizeTimeout(-time.Second)}, dlq.ErrInvalidOption},
		{"nil observer", []postgres.Option{postgres.WithObserver(nil)}, dlq.ErrNilObserver},
		{"typed nil observer", []postgres.Option{postgres.WithObserver(typedNilObs)}, dlq.ErrNilObserver},
		{"nil clock", []postgres.Option{postgres.WithClock(nil)}, dlq.ErrInvalidOption},
		{"nil idgen", []postgres.Option{postgres.WithIDGen(nil)}, dlq.ErrInvalidOption},
		{"empty entries table", []postgres.Option{postgres.WithEntriesTable("")}, dlq.ErrInvalidTableName},
		{"sqli entries table", []postgres.Option{postgres.WithEntriesTable("dlq; DROP TABLE x;--")}, dlq.ErrInvalidTableName},
		{"64 byte entries table", []postgres.Option{postgres.WithEntriesTable(strings.Repeat("a", 64))}, dlq.ErrInvalidTableName},
		{"3 part entries table", []postgres.Option{postgres.WithEntriesTable("a.b.c")}, dlq.ErrInvalidTableName},
		{"empty archive table", []postgres.Option{postgres.WithArchiveTable("")}, dlq.ErrInvalidTableName},
		{"sqli archive table", []postgres.Option{postgres.WithArchiveTable("dlq'")}, dlq.ErrInvalidTableName},
		{"64 byte archive table", []postgres.Option{postgres.WithArchiveTable(strings.Repeat("b", 64))}, dlq.ErrInvalidTableName},
		{"3 part archive table", []postgres.Option{postgres.WithArchiveTable("x.y.z")}, dlq.ErrInvalidTableName},
		{"matching table names", []postgres.Option{postgres.WithEntriesTable("s.t"), postgres.WithArchiveTable("s.t")}, dlq.ErrInvalidTableName},
		{"nil option", []postgres.Option{nil}, dlq.ErrInvalidOption},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := postgres.New(tc.opts...); !errors.Is(err, tc.wantErr) {
				t.Errorf("New(%s) error = %v, want %v", tc.name, err, tc.wantErr)
			}
		})
	}
}

// CFG-03
func TestNew_CustomDeterministicDeps(t *testing.T) {
	fixedTime := time.Date(2026, 12, 27, 10, 20, 30, 0, time.UTC)
	fixedID, err := uuid.Parse("12345678-1234-4234-8234-1234567890ab")
	if err != nil {
		t.Fatalf("parse uuid: %v", err)
	}
	obs := &unitSpyObserver{}

	opts := []postgres.Option{
		postgres.WithEntriesTable("billing.dlq_entries"),
		postgres.WithArchiveTable("billing.dlq_archive"),
		postgres.WithLeaseDuration(30 * time.Second),
		postgres.WithFinalizeTimeout(2 * time.Second),
		postgres.WithObserver(obs),
		postgres.WithClock(func() time.Time { return fixedTime }),
		postgres.WithIDGen(func() uuid.UUID { return fixedID }),
	}
	cfg := postgres.DefaultConfig()
	for _, opt := range opts {
		opt(&cfg)
	}
	if cfg.EntriesTable != "billing.dlq_entries" || cfg.ArchiveTable != "billing.dlq_archive" {
		t.Errorf("tables = (%q, %q)", cfg.EntriesTable, cfg.ArchiveTable)
	}
	if cfg.LeaseDuration != 30*time.Second || cfg.FinalizeTimeout != 2*time.Second {
		t.Errorf("durations = (%v, %v)", cfg.LeaseDuration, cfg.FinalizeTimeout)
	}
	if !cfg.Clock().Equal(fixedTime) {
		t.Errorf("Clock() = %v, want %v", cfg.Clock(), fixedTime)
	}
	if cfg.IDGen() != fixedID {
		t.Errorf("IDGen() = %v, want %v", cfg.IDGen(), fixedID)
	}
	if _, err := postgres.New(opts...); err != nil {
		t.Fatalf("New(custom) error = %v", err)
	}
}

// GRD-04
func TestGuards_ZeroValueDLQ(t *testing.T) {
	var d postgres.DLQ
	ctx := t.Context()
	id, err := uuid.Parse("aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa")
	if err != nil {
		t.Fatalf("parse uuid: %v", err)
	}

	if _, err := d.Record(ctx, nil, dlq.NewEntry{Queue: "q"}); !errors.Is(err, dlq.ErrInvalidOption) {
		t.Errorf("zero DLQ.Record error = %v, want %v", err, dlq.ErrInvalidOption)
	}
	if _, err := d.Get(ctx, nil, id); !errors.Is(err, dlq.ErrInvalidOption) {
		t.Errorf("zero DLQ.Get error = %v, want %v", err, dlq.ErrInvalidOption)
	}
	if _, err := d.Redrive(ctx, nil, id, dlq.RedriverFunc(func(context.Context, dlq.Entry) error { return nil })); !errors.Is(err, dlq.ErrInvalidOption) {
		t.Errorf("zero DLQ.Redrive error = %v, want %v", err, dlq.ErrInvalidOption)
	}
}

func TestNew_RejectsEquivalentTableNames(t *testing.T) {
	cases := []struct {
		name    string
		entries string
		archive string
	}{
		{"public qualified vs unqualified", "public.dlq_entries", "dlq_entries"},
		{"unqualified vs public qualified", "dlq_entries", "public.dlq_entries"},
		{"case-folded unqualified", "DLQ_ENTRIES", "dlq_entries"},
		{"case-folded schema and table", "Billing.DLQ_Entries", "billing.dlq_entries"},
		{"PUBLIC uppercase vs unqualified", "PUBLIC.DLQ_ENTRIES", "dlq_entries"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := postgres.New(
				postgres.WithEntriesTable(tc.entries),
				postgres.WithArchiveTable(tc.archive),
			); !errors.Is(err, dlq.ErrInvalidTableName) {
				t.Errorf("New(entries=%q, archive=%q) error = %v, want %v", tc.entries, tc.archive, err, dlq.ErrInvalidTableName)
			}
		})
	}
}
