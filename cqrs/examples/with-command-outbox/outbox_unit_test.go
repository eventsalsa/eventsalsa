package commandoutbox

import (
	"context"
	"errors"
	"testing"
	"time"

	watermillsql "github.com/ThreeDotsLabs/watermill-sql/v4/pkg/sql"
	"github.com/ThreeDotsLabs/watermill/message"

	"eventsalsa.dev/consumer/failure"
	"eventsalsa.dev/cqrs/command"
)

func TestTextMetadataSchema_AdaptsMetadataToStringForExecMode(t *testing.T) {
	t.Parallel()

	schema := NewOutboxSchema(OutboxTable)
	if got := schema.MessagesTable("ignored"); got != OutboxTable {
		t.Fatalf("MessagesTable = %q, want %q", got, OutboxTable)
	}
	if got := schema.PayloadColumnType("ignored"); got != "BYTEA" {
		t.Fatalf("PayloadColumnType = %q, want BYTEA", got)
	}

	m1 := message.NewMessage("u1", []byte{0xde, 0xad, 0xbe, 0xef})
	m1.Metadata.Set("eventsalsa_kind", "command")
	m2 := message.NewMessage("u2", []byte(`{"ok":true}`))
	m2.Metadata.Set("eventsalsa_kind", "event")

	q, err := schema.InsertQuery(watermillsql.InsertQueryParams{
		Topic: OutboxTopic,
		Msgs:  message.Messages{m1, m2},
	})
	if err != nil {
		t.Fatalf("InsertQuery: %v", err)
	}
	if len(q.Args) != 6 {
		t.Fatalf("len(q.Args) = %d, want 6", len(q.Args))
	}
	if _, ok := q.Args[1].([]byte); !ok {
		t.Fatalf("payload arg 1 should stay []byte, got %T", q.Args[1])
	}
	if _, ok := q.Args[4].([]byte); !ok {
		t.Fatalf("payload arg 4 should stay []byte, got %T", q.Args[4])
	}
	for _, idx := range []int{2, 5} {
		if _, ok := q.Args[idx].(string); !ok {
			t.Fatalf("metadata arg %d should be string for QueryExecModeExec, got %T", idx, q.Args[idx])
		}
	}
}

func TestHelpers_ValidationAndRetryFilter(t *testing.T) {
	t.Parallel()

	if err := validateIdent("outbox_messages_2026_12_22"); err != nil {
		t.Fatalf("valid ident rejected: %v", err)
	}
	if err := validateIdent("bad; DROP TABLE x"); err == nil {
		t.Fatal("expected invalid ident error")
	}

	upper, err := parsePartitionUpperBound("FOR VALUES FROM ('2026-11-01 00:00:00') TO ('2026-11-02 00:00:00')")
	if err != nil {
		t.Fatalf("parsePartitionUpperBound: %v", err)
	}
	want := time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)
	if !upper.Equal(want) {
		t.Fatalf("upper = %v, want %v", upper, want)
	}

	base := errors.New("boom")
	if !ShouldRetrySubscriberError(base) {
		t.Fatal("transient error should be retryable")
	}
	for _, nonRetryable := range []error{
		context.Canceled,
		context.DeadlineExceeded,
		command.Reject(base),
		failure.Permanent(base),
	} {
		if ShouldRetrySubscriberError(nonRetryable) {
			t.Fatalf("error %v should not be retryable", nonRetryable)
		}
	}
}
