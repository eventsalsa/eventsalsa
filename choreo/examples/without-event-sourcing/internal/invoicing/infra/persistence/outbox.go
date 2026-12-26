package persistence

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

const StreamType = "Invoice"

// SQLOutboxWriter encodes domain events with the generated encrypted eventmap-gen Codec and
// inserts them into invoicing.outbox_events inside the active PostgreSQL transaction.
type SQLOutboxWriter struct {
	codec  *Codec[*KeyStore]
	crypto *KeyStore
}

// NewSQLOutboxWriter constructs an outbox writer backed by codec and crypto.
func NewSQLOutboxWriter(codec *Codec[*KeyStore], crypto *KeyStore) (*SQLOutboxWriter, error) {
	if codec == nil || crypto == nil {
		return nil, errors.New("invoicing persistence: codec and crypto store are required")
	}
	return &SQLOutboxWriter{codec: codec, crypto: crypto}, nil
}

// Write serializes each emitted event and inserts it into invoicing.outbox_events inside tx.
func (w *SQLOutboxWriter) Write(ctx context.Context, tx pgx.Tx, invoiceID string, emitted []any) error {
	for _, ev := range emitted {
		encoded, err := w.codec.Encode(ctx, w.crypto, StreamType, invoiceID, ev)
		if err != nil {
			return fmt.Errorf("encode outbox event %T: %w", ev, err)
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO invoicing.outbox_events (
				event_id,
				invoice_id,
				event_type,
				event_version,
				payload
			) VALUES ($1, $2, $3, $4, $5)
		`,
			encoded.EventID,
			invoiceID,
			encoded.EventType,
			encoded.EventVersion,
			encoded.Payload,
		); err != nil {
			return fmt.Errorf("insert outbox event %s: %w", encoded.EventType, err)
		}
	}
	return nil
}
