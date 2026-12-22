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
// reactors to preserve causal parents and scenario flow keys.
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
	if saved, ok := rec.LookupTraceState(evtKey(evID)); ok {
		if saved.TraceID == "" && pe.TraceID.Valid {
			saved.TraceID = pe.TraceID.String
		}
		if saved.CurrentStepID == "" {
			saved.CurrentStepID = evID
		}
		return choreo.WithTraceState(ctx, saved)
	}

	existing, hasExisting := choreo.TraceStateFromContext(ctx)
	traceID := existing.TraceID
	if pe.TraceID.Valid && strings.TrimSpace(pe.TraceID.String) != "" {
		traceID = pe.TraceID.String
	}
	flowKey := existing.FlowKey
	if !hasExisting && pe.CausationID.Valid {
		if parentState, ok := rec.LookupTraceState(cmdKey(pe.CausationID.String)); ok {
			if flowKey == "" {
				flowKey = parentState.FlowKey
			}
			if traceID == "" {
				traceID = parentState.TraceID
			}
		}
	}

	return choreo.WithTraceState(ctx, choreo.TraceState{
		TraceID:       traceID,
		CurrentStepID: evID,
		FlowKey:       flowKey,
	})
}

func resolveContextForCommand(ctx context.Context, rec *choreo.Recorder) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	state, hasState := choreo.TraceStateFromContext(ctx)
	obs, hasObs := cqrs.ObservabilityFromContext(ctx)
	if !hasObs {
		return ctx
	}

	updated := state
	changed := false
	if updated.TraceID == "" && obs.TraceID != "" {
		updated.TraceID = obs.TraceID
		changed = true
	}
	if updated.CurrentStepID == "" && obs.CausationID != "" && rec != nil {
		if evState, ok := rec.LookupTraceState(evtKey(obs.CausationID)); ok {
			updated = mergeTraceState(updated, evState)
			changed = true
		} else if cmdState, ok := rec.LookupTraceState(cmdKey(obs.CausationID)); ok {
			updated = mergeTraceState(updated, cmdState)
			changed = true
		} else if !hasState {
			updated.CurrentStepID = obs.CausationID
			changed = true
		}
	}
	if changed {
		return choreo.WithTraceState(ctx, updated)
	}
	return ctx
}

func mergeTraceState(dst, src choreo.TraceState) choreo.TraceState {
	if dst.TraceID == "" {
		dst.TraceID = src.TraceID
	}
	if dst.FlowKey == "" {
		dst.FlowKey = src.FlowKey
	}
	if dst.CurrentStepID == "" {
		dst.CurrentStepID = src.CurrentStepID
	}
	return dst
}
