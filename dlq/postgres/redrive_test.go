package postgres

import (
	"context"
	"errors"
	"strings"
	"testing"
	"unicode/utf8"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"eventsalsa.dev/dlq"
)

func TestSanitizeErrorText_BoundedAllocation(t *testing.T) {
	// 4 MiB error message with invalid UTF-8 and NUL bytes scattered at the start.
	bigErr := errors.New(strings.Repeat("a\x00"+string([]byte{0xff}), 2<<20))

	got := sanitizeErrorText(bigErr)
	if len(got) > maxRedriveErrorBytes {
		t.Fatalf("len(got) = %d, want <= %d", len(got), maxRedriveErrorBytes)
	}
	if !utf8.ValidString(got) || strings.ContainsRune(got, '\x00') {
		t.Fatalf("output invalid UTF-8 or contains NUL")
	}

	// Allocation budget: sanitizing a 4 MiB error must NOT allocate multi-MB copies.
	allocs := testing.AllocsPerRun(5, func() {
		_ = sanitizeErrorText(bigErr)
	})
	var bytesAlloc float64
	if allocs > 0 {
		// Measure exact bytes allocated using testing.Benchmark.
		res := testing.Benchmark(func(b *testing.B) {
			b.ReportAllocs()
			for range b.N {
				_ = sanitizeErrorText(bigErr)
			}
		})
		bytesAlloc = float64(res.AllocedBytesPerOp())
	}
	if bytesAlloc > 256*1024 {
		t.Fatalf("sanitizeErrorText allocated %.0f bytes/op on 4 MiB error, want <= 262144", bytesAlloc)
	}

	// Verify exact output equivalence on short tricky inputs.
	cases := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"clean error", "clean error"},
		{"a\x00b\x00c", "abc"},
		{"\xff\xfe", "\uFFFD"},
		{"\xff\x00\xff", "\uFFFD\uFFFD"},
		{"ok\xff\xfe!", "ok\uFFFD!"},
	}
	for _, tc := range cases {
		if got := sanitizeErrorText(errors.New(tc.in)); got != tc.want {
			t.Errorf("sanitizeErrorText(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

type nilTxBeginner struct{}

func (nilTxBeginner) Exec(context.Context, string, ...any) (pgconn.CommandTag, error) {
	return pgconn.CommandTag{}, nil
}

func (nilTxBeginner) Query(context.Context, string, ...any) (pgx.Rows, error) {
	return nil, nil
}

func (nilTxBeginner) QueryRow(context.Context, string, ...any) pgx.Row {
	return nil
}

func (nilTxBeginner) BeginTx(context.Context, pgx.TxOptions) (pgx.Tx, error) {
	return nil, nil
}

func TestBeginTx_NilTxGuard(t *testing.T) {
	q, err := New()
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ctx := t.Context()
	db := nilTxBeginner{}
	id := uuid.New()

	if _, err := q.RecordBatch(ctx, db, []dlq.NewEntry{{Queue: "q"}}); !errors.Is(err, dlq.ErrNilTx) {
		t.Errorf("RecordBatch(nil tx) error = %v, want ErrNilTx", err)
	}
	if _, err := q.Redrive(ctx, db, id, dlq.RedriverFunc(func(context.Context, dlq.Entry) error { return nil })); !errors.Is(err, dlq.ErrNilTx) {
		t.Errorf("Redrive(nil tx) error = %v, want ErrNilTx", err)
	}
	if _, err := q.RedriveTx(ctx, db, id, func(context.Context, pgx.Tx, dlq.Entry) error { return nil }); !errors.Is(err, dlq.ErrNilTx) {
		t.Errorf("RedriveTx(nil tx) error = %v, want ErrNilTx", err)
	}
	if _, err := q.Resolve(ctx, db, id, dlq.ResolveOptions{}); !errors.Is(err, dlq.ErrNilTx) {
		t.Errorf("Resolve(nil tx) error = %v, want ErrNilTx", err)
	}
	if _, err := q.Discard(ctx, db, id, dlq.DiscardOptions{}); !errors.Is(err, dlq.ErrNilTx) {
		t.Errorf("Discard(nil tx) error = %v, want ErrNilTx", err)
	}
	if _, err := q.ScrubBySubject(ctx, db, "subj"); !errors.Is(err, dlq.ErrNilTx) {
		t.Errorf("ScrubBySubject(nil tx) error = %v, want ErrNilTx", err)
	}
}
