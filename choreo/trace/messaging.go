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
	bc              string
	policyName      string
	policyRequested bool
}

// WithPolicy instructs ForMessageMetadata to resolve strictly against the policy step recorded
// by WrapReactor or WrapTxReactor for (bc, policyName, eventID) or (bc, policyName, causationID).
// On blank arguments, nil recorder, or cache miss, CurrentStepID is left empty rather than
// falling back to event/command correlations or raw header IDs.
func WithPolicy(bc, policyName string) MessageMetadataOption {
	return func(cfg *messageMetadataConfig) {
		cfg.policyRequested = true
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
// hop so downstream commands attach strictly beneath the recorded policy step.
//
// On recorder cache hits, TraceID always comes from meta[MetaTraceID] and is
// never recovered from cached TraceState.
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

	wireTraceID := strings.TrimSpace(meta[messaging.MetaTraceID])
	eventID := strings.TrimSpace(meta[messaging.MetaEventID])
	causationID := strings.TrimSpace(meta[messaging.MetaCausationID])
	parentID := firstNonEmpty(eventID, causationID)

	if rec != nil {
		if saved, ok := lookupMessageTraceState(rec, eventID, causationID, cfg); ok {
			stepID := saved.CurrentStepID
			if stepID == "" && !cfg.policyRequested {
				stepID = parentID
			}
			return choreo.WithTraceState(ctx, choreo.TraceState{
				TraceID:       wireTraceID,
				CurrentStepID: stepID,
				FlowKey:       saved.FlowKey,
			})
		}
	}

	existing, hasExisting := choreo.TraceStateFromContext(ctx)
	next, ok := resolveMessageFallbackState(existing, hasExisting, wireTraceID, parentID, cfg.policyRequested)
	if !ok {
		return ctx
	}
	return choreo.WithTraceState(ctx, next)
}

func resolveMessageFallbackState(
	existing choreo.TraceState,
	hasExisting bool,
	wireTraceID string,
	parentID string,
	policyRequested bool,
) (choreo.TraceState, bool) {
	if policyRequested {
		flowKey := existing.FlowKey
		if wireTraceID != "" && existing.TraceID != "" && wireTraceID != existing.TraceID {
			flowKey = ""
		}
		if !hasExisting && wireTraceID == "" {
			return choreo.TraceState{}, false
		}
		return choreo.TraceState{
			TraceID: wireTraceID,
			FlowKey: flowKey,
		}, true
	}

	if wireTraceID != "" && existing.TraceID != "" && wireTraceID != existing.TraceID {
		return choreo.TraceState{
			TraceID:       wireTraceID,
			CurrentStepID: parentID,
		}, true
	}
	nextTraceID := firstNonEmpty(wireTraceID, existing.TraceID)
	nextStepID := firstNonEmpty(parentID, existing.CurrentStepID)
	if !hasExisting && nextTraceID == "" && nextStepID == "" {
		return choreo.TraceState{}, false
	}
	return choreo.TraceState{
		TraceID:       nextTraceID,
		CurrentStepID: nextStepID,
		FlowKey:       existing.FlowKey,
	}, true
}

func lookupMessageTraceState(rec *choreo.Recorder, eventID, causationID string, cfg messageMetadataConfig) (choreo.TraceState, bool) {
	if cfg.policyRequested {
		if cfg.bc == "" || cfg.policyName == "" {
			return choreo.TraceState{}, false
		}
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
		return choreo.TraceState{}, false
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
