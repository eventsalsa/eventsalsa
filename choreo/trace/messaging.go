package trace

import (
	"context"
	"strings"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/cqrs/messaging"
)

// ForMessageMetadata rehydrates choreo.TraceState onto ctx from canonical
// eventsalsa.dev/cqrs/messaging headers (MetaTraceID, MetaEventID, and
// MetaCausationID) and any matching correlation saved in rec.
//
// It intentionally takes a plain map[string]string so choreo/trace stays free
// of broker/transport dependencies (such as Watermill).
func ForMessageMetadata(ctx context.Context, rec *choreo.Recorder, meta map[string]string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if len(meta) == 0 {
		return ctx
	}

	traceID := strings.TrimSpace(meta[messaging.MetaTraceID])
	eventID := strings.TrimSpace(meta[messaging.MetaEventID])
	causationID := strings.TrimSpace(meta[messaging.MetaCausationID])
	parentID := firstNonEmpty(eventID, causationID)

	if rec != nil {
		if saved, ok := lookupMessageTraceState(rec, eventID, causationID); ok {
			if saved.TraceID == "" {
				saved.TraceID = traceID
			}
			if saved.CurrentStepID == "" {
				saved.CurrentStepID = parentID
			}
			return choreo.WithTraceState(ctx, saved)
		}
	}

	existing, hasExisting := choreo.TraceStateFromContext(ctx)
	nextTraceID := firstNonEmpty(traceID, existing.TraceID)
	nextStepID := firstNonEmpty(existing.CurrentStepID, parentID)
	if !hasExisting && nextTraceID == "" && nextStepID == "" {
		return ctx
	}
	return choreo.WithTraceState(ctx, choreo.TraceState{
		TraceID:       nextTraceID,
		CurrentStepID: nextStepID,
		FlowKey:       existing.FlowKey,
	})
}

func lookupMessageTraceState(rec *choreo.Recorder, eventID, causationID string) (choreo.TraceState, bool) {
	if eventID != "" {
		if saved, ok := rec.LookupTraceState(evtKey(eventID)); ok {
			return saved, true
		}
	}
	if causationID != "" {
		if saved, ok := rec.LookupTraceState(evtKey(causationID)); ok {
			return saved, true
		}
		if saved, ok := rec.LookupTraceState(cmdKey(causationID)); ok {
			return saved, true
		}
	}
	return choreo.TraceState{}, false
}
