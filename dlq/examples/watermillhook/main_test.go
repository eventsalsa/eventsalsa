package main

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"uuid"

	"github.com/ThreeDotsLabs/watermill/message"

	"eventsalsa.dev/dlq"
)

type spyPublisher struct {
	topic string
	msgs  []*message.Message
}

func (p *spyPublisher) Publish(topic string, messages ...*message.Message) error {
	p.topic = topic
	p.msgs = append(p.msgs, messages...)
	return nil
}

func (p *spyPublisher) Close() error { return nil }

func TestWatermillDLQMiddleware_PropagatesCancellation(t *testing.T) {
	t.Parallel()

	// nil pool/DLQ would return an error if Record were ever invoked.
	mw := newWatermillDLQMiddleware(nil, nil, dlqQueueName, ordersTopic, handlerMaxRetries)
	for _, wantErr := range []error{context.Canceled, context.DeadlineExceeded} {
		h := mw(func(*message.Message) ([]*message.Message, error) {
			return nil, wantErr
		})
		_, err := h(message.NewMessage("msg-cancel", []byte(`{}`)))
		if !errors.Is(err, wantErr) {
			t.Fatalf("error = %v, want %v", err, wantErr)
		}
	}
}

func TestBuildWatermillDLQEntry_Classification(t *testing.T) {
	t.Parallel()

	msg := message.NewMessage("msg-1", []byte(`{bad`))
	msg.Metadata.Set(subjectIDHdr, "cust-1")
	msg.Metadata.Set(correlationIDHdr, "corr-1")

	permEntry, err := buildWatermillDLQEntry(msg, dlqQueueName, ordersTopic, 2, markPermanent(errors.New("bad json")))
	if err != nil {
		t.Fatalf("buildWatermillDLQEntry permanent: %v", err)
	}
	if permEntry.ErrorClass != dlq.ErrorClassPermanent || permEntry.Attempts != 1 {
		t.Errorf("permanent entry = (%q, %d), want (%q, 1)", permEntry.ErrorClass, permEntry.Attempts, dlq.ErrorClassPermanent)
	}
	if permEntry.IdempotencyKey != dlqQueueName+":msg-1" || permEntry.SubjectID != "cust-1" || permEntry.Source != ordersTopic {
		t.Errorf("unexpected permanent entry fields: %+v", permEntry)
	}

	retryEntry, err := buildWatermillDLQEntry(msg, dlqQueueName, ordersTopic, 2, errors.New("503"))
	if err != nil {
		t.Fatalf("buildWatermillDLQEntry retryable: %v", err)
	}
	if retryEntry.ErrorClass != dlq.ErrorClassRetriesExhausted || retryEntry.Attempts != 3 {
		t.Errorf("retry entry = (%q, %d), want (%q, 3)", retryEntry.ErrorClass, retryEntry.Attempts, dlq.ErrorClassRetriesExhausted)
	}

	var meta watermillEnvelopeMeta
	if err := json.Unmarshal(permEntry.Metadata, &meta); err != nil {
		t.Fatalf("unmarshal metadata: %v", err)
	}
	if meta.Topic != ordersTopic || meta.Headers[correlationIDHdr] != "corr-1" {
		t.Errorf("unexpected metadata: %+v", meta)
	}
}

func TestWatermillRedriver_RestoresTopicHeadersAndRejectsInvalidMeta(t *testing.T) {
	t.Parallel()

	pub := &spyPublisher{}
	redriver := newWatermillRedriver(pub)

	entryID := uuid.New()
	meta, err := json.Marshal(watermillEnvelopeMeta{
		Topic:   ordersTopic,
		Headers: map[string]string{correlationIDHdr: "corr-42", subjectIDHdr: "cust-42"},
	})
	if err != nil {
		t.Fatalf("marshal meta: %v", err)
	}

	entry := dlq.Entry{
		ID:         entryID,
		OriginalID: "orig-42",
		Payload:    []byte(`{"order_id":"order-42"}`),
		Metadata:   meta,
	}
	if err := redriver.Redrive(t.Context(), entry); err != nil {
		t.Fatalf("Redrive: %v", err)
	}
	if pub.topic != ordersTopic || len(pub.msgs) != 1 {
		t.Fatalf("published topic=%q count=%d", pub.topic, len(pub.msgs))
	}
	got := pub.msgs[0]
	if got.UUID != "orig-42" || string(got.Payload) != string(entry.Payload) {
		t.Errorf("unexpected message uuid=%q payload=%q", got.UUID, got.Payload)
	}
	if got.Metadata.Get(correlationIDHdr) != "corr-42" || got.Metadata.Get(redrivenFromHdr) != entryID.String() {
		t.Errorf("unexpected headers: %+v", got.Metadata)
	}

	if err := redriver.Redrive(t.Context(), dlq.Entry{Metadata: json.RawMessage(`{invalid`)}); err == nil {
		t.Error("expected error for malformed metadata")
	}
	if err := redriver.Redrive(t.Context(), dlq.Entry{Metadata: json.RawMessage(`{"headers":{}}`)}); err == nil {
		t.Error("expected error for missing topic in metadata")
	}
}
