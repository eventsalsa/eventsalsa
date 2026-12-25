package trace

import (
	"context"
	"strings"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/cqrs/messaging"
)

// MessageMetadataOption configures how ForMessageMetadata resolves saved trace state.
type MessageMetadataOption func(*messageMetadataConfig)

type messageMetadataConfig struct {
	bc         string
	policyName string
}

// WithPolicy instructs ForMessageMetadata to prefer the policy step recorded
// by WrapReactor or WrapTxReactor for (bc, policyName, eventID) before falling
// back to the originating event or command step.
func WithPolicy(bc, policyName string) MessageMetadataOption {
	return func(cfg *messageMetadataConfig) {
		cfg.bc = strings.TrimSpace(bc)
		cfg.policyName = strings.TrimSpace(policyName)
	}
}

// ForMessageMetadata rehydrates choreo.TraceState onto ctx from canonical
// eventsalsa.dev/cqrs/messaging headers (MetaTraceID, MetaEventID, and
// MetaCausationID) and any matching correlation saved in rec.
//
// Pass WithPolicy(bc, policyName) when rehydrating follow-up command messages
// emitted by a WrapReactor or WrapTxReactor policy across an outbox or broker
// hop so downstream commands attach beneath the policy step rather than the
// originating event.
//
// It intentionally takes a plain map[string]string so choreo/trace stays free
// of broker/transport dependencies (such as Watermill).
func ForMessageMetadata(ctx context.Context, rec *choreo.Recorder, meta map[string]string, opts ...MessageMetadataOption) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if len(meta) == 0 {
		return ctx
	}

	var cfg messageMetadataConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	traceID := strings.TrimSpace(meta[messaging.MetaTraceID])
	eventID := strings.TrimSpace(meta[messaging.MetaEventID])
	causationID := strings.TrimSpace(meta[messaging.MetaCausationID])
	parentID := firstNonEmpty(eventID, causationID)

	if rec != nil {
		if saved, ok := lookupMessageTraceState(rec, eventID, causationID, cfg); ok {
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
	if traceID != "" && existing.TraceID != "" && traceID != existing.TraceID {
		return choreo.WithTraceState(ctx, choreo.TraceState{
			TraceID:       traceID,
			CurrentStepID: parentID,
		})
	}
	nextTraceID := firstNonEmpty(traceID, existing.TraceID)
	nextStepID := firstNonEmpty(parentID, existing.CurrentStepID)
	if !hasExisting && nextTraceID == "" && nextStepID == "" {
		return ctx
	}
	return choreo.WithTraceState(ctx, choreo.TraceState{
		TraceID:       nextTraceID,
		CurrentStepID: nextStepID,
		FlowKey:       existing.FlowKey,
	})
}

func lookupMessageTraceState(rec *choreo.Recorder, eventID, causationID string, cfg messageMetadataConfig) (choreo.TraceState, bool) {
	if cfg.bc != "" && cfg.policyName != "" {
		if eventID != "" {
			if saved, ok := rec.LookupTraceState(policyKey(cfg.bc, cfg.policyName, eventID)); ok {
				return saved, true
			}
		}
		if causationID != "" {
			if saved, ok := rec.LookupTraceState(policyKey(cfg.bc, cfg.policyName, causationID)); ok {
				return saved, true
			}
		}
	}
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
