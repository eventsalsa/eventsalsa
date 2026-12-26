package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"
	"uuid"

	"eventsalsa.dev/consumer"
)

func TestLoggingObserver_ShapeFlags(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	obs := &LoggingObserver{logger: logger}
	ctx := context.Background()

	obs.OnBatchProcessed(ctx, consumer.BatchStats{
		HandlerName:   "proj",
		Detached:      false,
		IsReactor:     false,
		EventsRead:    3,
		EventsHandled: 2,
		Duration:      10 * time.Millisecond,
	})
	obs.OnBatchProcessed(ctx, consumer.BatchStats{
		HandlerName: "react",
		Detached:    true,
		IsReactor:   true,
		Error:       errors.New("boom"),
	})
	obs.OnHandlerDegraded(ctx, consumer.DegradedStats{
		HandlerName:         "react",
		ConsecutiveFailures: 2,
		FirstFailureAt:      time.Now(),
		IsReactor:           true,
		LastError:           errors.New("temporary"),
	})
	obs.OnPoisonBatchSkipped(ctx, consumer.PoisonBatchStats{
		HandlerName:         "react",
		TargetTransactionID: 42,
		TargetPosition:      7,
		EventCount:          1,
		IsReactor:           true,
		Cause:               errors.New("permanent"),
	})
	obs.OnHeartbeat(ctx, consumer.DaemonStats{
		InstanceID: uuid.New(),
		IsLeader:   true,
	})
	obs.OnRebalance(ctx, map[string]uuid.UUID{"proj": uuid.New()})
	obs.OnUnregisteredHandlerAssigned(ctx, consumer.UnregisteredHandlerStats{
		InstanceID:  uuid.New(),
		HandlerName: "ghost",
	})

	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 7 {
		t.Fatalf("got %d log lines, want 7:\n%s", len(lines), buf.String())
	}

	decode := func(idx int) map[string]any {
		t.Helper()
		var rec map[string]any
		if err := json.Unmarshal([]byte(lines[idx]), &rec); err != nil {
			t.Fatalf("decode line %d: %v", idx, err)
		}
		return rec
	}

	projBatch := decode(0)
	if projBatch["detached"] != false || projBatch["is_reactor"] != false {
		t.Fatalf("proj batch flags mismatch: %+v", projBatch)
	}
	reactBatch := decode(1)
	if reactBatch["detached"] != true || reactBatch["is_reactor"] != true {
		t.Fatalf("reactor batch flags mismatch: %+v", reactBatch)
	}
	degraded := decode(2)
	if degraded["is_reactor"] != true {
		t.Fatalf("degraded is_reactor mismatch: %+v", degraded)
	}
	poison := decode(3)
	if poison["is_reactor"] != true {
		t.Fatalf("poison is_reactor mismatch: %+v", poison)
	}
}

func TestSlogLoggerBridge(t *testing.T) {
	var buf bytes.Buffer
	base := slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	bridged := newSlogLogger(base)
	ctx := context.Background()

	bridged.Debug(ctx, "dbg", "k", "v")
	bridged.Info(ctx, "inf", "count", 3)
	bridged.Error(ctx, "err", "reason", "timeout")

	out := buf.String()
	for _, want := range []string{`"msg":"dbg"`, `"msg":"inf"`, `"msg":"err"`, `"reason":"timeout"`} {
		if !strings.Contains(out, want) {
			t.Fatalf("log output missing %s:\n%s", want, out)
		}
	}
}
