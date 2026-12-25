// Package trace provides integration-test decorators connecting eventsalsa components
// (cqrs, store, cqrs/persistence/postgres, and consumer) to a choreo.Recorder without
// modifying application domain logic or core library packages.
package trace

import (
	"context"
	"strconv"
	"strings"
	"uuid"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/cqrs"
	"eventsalsa.dev/store"
)

func cmdKey(commandID string) string {
	return "cmd:" + strings.TrimSpace(commandID)
}

func evtKey(eventID string) string {
	return "evt:" + strings.TrimSpace(eventID)
}

func policyKey(bc, policyName, eventID string) string {
	bc = strings.TrimSpace(bc)
	policyName = strings.TrimSpace(policyName)
	eventID = strings.TrimSpace(eventID)
	var b strings.Builder
	b.Grow(len(bc) + len(policyName) + len(eventID) + 24)
	b.WriteString("policy:")
	b.WriteString(strconv.Itoa(len(bc)))
	b.WriteByte(':')
	b.WriteString(bc)
	b.WriteByte(':')
	b.WriteString(strconv.Itoa(len(policyName)))
	b.WriteByte(':')
	b.WriteString(policyName)
	b.WriteByte(':')
	b.WriteString(eventID)
	return b.String()
}

// ForEvent rehydrates choreo.TraceState onto ctx from a settled store.PersistedEvent and any
// matching trace correlation saved in rec, enabling async projections, batch handlers, and
// reactors to preserve causal parents and scenario flow keys. TraceID comes from pe.TraceID
// (or an existing context TraceID when pe.TraceID is absent) and is never recovered from the
// recorder cache.
//
//nolint:gocritic // hugeParam: matches store.PersistedEvent value contract
func ForEvent(ctx context.Context, rec *choreo.Recorder, pe store.PersistedEvent) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if rec == nil || pe.EventID == uuid.Nil() {
		return ctx
	}

	evID := pe.EventID.String()
	wireTraceID := persistedEventTraceID(pe)
	existing, hasExisting := choreo.TraceStateFromContext(ctx)
	traceID, flowKey := resolveEventBaseState(existing, wireTraceID)

	if saved, ok := rec.LookupTraceState(evtKey(evID)); ok {
		return choreo.WithTraceState(ctx, resolveCachedEventTraceState(traceID, evID, flowKey, saved))
	}

	if !hasExisting && pe.CausationID.Valid {
		if parentState, ok := rec.LookupTraceState(cmdKey(pe.CausationID.String)); ok {
			if flowKey == "" {
				flowKey = parentState.FlowKey
			}
		}
	}

	return choreo.WithTraceState(ctx, choreo.TraceState{
		TraceID:       traceID,
		CurrentStepID: evID,
		FlowKey:       flowKey,
	})
}

//nolint:gocritic // hugeParam: matches store.PersistedEvent value contract
func persistedEventTraceID(pe store.PersistedEvent) string {
	if !pe.TraceID.Valid {
		return ""
	}
	return strings.TrimSpace(pe.TraceID.String)
}

func resolveEventBaseState(existing choreo.TraceState, wireTraceID string) (traceID, flowKey string) {
	traceID = wireTraceID
	if traceID == "" {
		traceID = existing.TraceID
	}
	flowKey = existing.FlowKey
	if wireTraceID != "" && existing.TraceID != "" && wireTraceID != existing.TraceID {
		flowKey = ""
	}
	return traceID, flowKey
}

func resolveCachedEventTraceState(traceID, evID, flowKey string, saved choreo.TraceState) choreo.TraceState {
	if saved.FlowKey != "" {
		flowKey = saved.FlowKey
	}
	return choreo.TraceState{
		TraceID:       traceID,
		CurrentStepID: evID,
		FlowKey:       flowKey,
	}
}

func resolveContextForCommand(ctx context.Context, rec *choreo.Recorder) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	state, _ := choreo.TraceStateFromContext(ctx)
	obs, hasObs := cqrs.ObservabilityFromContext(ctx)
	if !hasObs {
		return ctx
	}

	obsTraceID := strings.TrimSpace(obs.TraceID)
	obsCausationID := strings.TrimSpace(obs.CausationID)

	updated := state
	changed := false
	if updated.TraceID == "" && obsTraceID != "" {
		updated.TraceID = obsTraceID
		changed = true
	}
	if updated.CurrentStepID == "" && obsCausationID != "" && rec != nil {
		if evState, ok := rec.LookupTraceState(evtKey(obsCausationID)); ok {
			updated = mergeCausalLink(updated, evState)
			changed = true
		} else if cmdState, ok := rec.LookupTraceState(cmdKey(obsCausationID)); ok {
			updated = mergeCausalLink(updated, cmdState)
			changed = true
		}
	}
	if changed {
		return choreo.WithTraceState(ctx, updated)
	}
	return ctx
}

func mergeCausalLink(dst, src choreo.TraceState) choreo.TraceState {
	if dst.FlowKey == "" {
		dst.FlowKey = src.FlowKey
	}
	if dst.CurrentStepID == "" {
		dst.CurrentStepID = src.CurrentStepID
	}
	return dst
}
