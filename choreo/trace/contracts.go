package trace

import (
	"context"
	"errors"
	"strings"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/cqrs/messaging"
)

// RunOutboundContract is a transport-agnostic test-seam decorator around outbound integration
// contract publishing. It executes fn inside a BoundaryOutboundACL -> BoundaryIntegrationEvent
// span pair under bc. Inputs (non-empty bc, contract, aclName, and non-nil fn) are validated
// even when rec is nil.
func RunOutboundContract(
	ctx context.Context,
	rec *choreo.Recorder,
	bc, contract, aclName string,
	fn func(context.Context) error,
) error {
	if ctx == nil {
		ctx = context.Background()
	}
	trimmedBC := strings.TrimSpace(bc)
	if trimmedBC == "" {
		return errors.New("choreo/trace: bounded context cannot be empty")
	}
	trimmedContract := strings.TrimSpace(contract)
	if trimmedContract == "" {
		return errors.New("choreo/trace: contract cannot be empty")
	}
	trimmedACL := strings.TrimSpace(aclName)
	if trimmedACL == "" {
		return errors.New("choreo/trace: aclName cannot be empty")
	}
	if fn == nil {
		return errors.New("choreo/trace: outbound contract callback cannot be nil")
	}
	if rec == nil {
		return fn(ctx)
	}

	return runStepWithPanicOutcome(ctx, rec, trimmedBC, &choreo.Step{
		Kind:         choreo.KindBoundary,
		BoundaryRole: choreo.BoundaryOutboundACL,
		Name:         trimmedACL,
		Contract:     trimmedContract,
	}, func(aclCtx context.Context) error {
		var ieState choreo.TraceState
		var hasIEState bool
		err := runStepWithPanicOutcome(aclCtx, rec, trimmedBC, &choreo.Step{
			Kind:         choreo.KindBoundary,
			BoundaryRole: choreo.BoundaryIntegrationEvent,
			Name:         trimmedContract,
			Contract:     trimmedContract,
		}, func(ieCtx context.Context) error {
			ieState, hasIEState = choreo.TraceStateFromContext(ieCtx)
			return fn(ieCtx)
		})
		if err == nil && hasIEState && ieState.CurrentStepID != "" {
			key := evtKey(ieState.CurrentStepID)
			if _, exists := rec.LookupTraceState(key); !exists {
				rec.BindTraceState(key, ieState)
			}
		}
		return err
	})
}

// RunInboundContract is a transport-agnostic test-seam decorator around inbound integration
// contract consumption. It rehydrates causal trace state from meta via ForMessageMetadata and
// executes fn inside a BoundaryInboundACL span under bc. Inputs (non-empty bc, contract,
// aclName, and non-nil fn) are validated even when rec is nil.
func RunInboundContract(
	ctx context.Context,
	rec *choreo.Recorder,
	bc, contract, aclName string,
	meta map[string]string,
	fn func(context.Context) error,
) error {
	if ctx == nil {
		ctx = context.Background()
	}
	trimmedBC := strings.TrimSpace(bc)
	if trimmedBC == "" {
		return errors.New("choreo/trace: bounded context cannot be empty")
	}
	trimmedContract := strings.TrimSpace(contract)
	if trimmedContract == "" {
		return errors.New("choreo/trace: contract cannot be empty")
	}
	trimmedACL := strings.TrimSpace(aclName)
	if trimmedACL == "" {
		return errors.New("choreo/trace: aclName cannot be empty")
	}
	if fn == nil {
		return errors.New("choreo/trace: inbound contract callback cannot be nil")
	}
	if rec == nil {
		return fn(ctx)
	}

	hydratedCtx := ForMessageMetadata(ctx, rec, meta)
	return runStepWithPanicOutcome(hydratedCtx, rec, trimmedBC, &choreo.Step{
		Kind:         choreo.KindBoundary,
		BoundaryRole: choreo.BoundaryInboundACL,
		Name:         trimmedACL,
		Contract:     trimmedContract,
	}, fn)
}

// RunPolicy is a transport-agnostic test-seam decorator around domain policy execution.
// It rehydrates causal trace state from meta via ForMessageMetadata, executes fn inside a
// KindPolicy span under bc, and binds policyKey(bc, policyName, eventID) when fn returns nil
// (preserving the first succeeded binding on redelivery, symmetric with WrapReactor).
// Inputs (non-empty bc, policyName, and non-nil fn) are validated even when rec is nil.
func RunPolicy(
	ctx context.Context,
	rec *choreo.Recorder,
	bc, policyName string,
	meta map[string]string,
	fn func(context.Context) error,
) error {
	if ctx == nil {
		ctx = context.Background()
	}
	trimmedBC := strings.TrimSpace(bc)
	if trimmedBC == "" {
		return errors.New("choreo/trace: bounded context cannot be empty")
	}
	trimmedPolicy := strings.TrimSpace(policyName)
	if trimmedPolicy == "" {
		return errors.New("choreo/trace: policyName cannot be empty")
	}
	if fn == nil {
		return errors.New("choreo/trace: policy callback cannot be nil")
	}
	if rec == nil {
		return fn(ctx)
	}

	hydratedCtx := ForMessageMetadata(ctx, rec, meta)
	eventID := strings.TrimSpace(meta[messaging.MetaEventID])
	var stepState choreo.TraceState
	var hasStepState bool
	err := runStepWithPanicOutcome(hydratedCtx, rec, trimmedBC, &choreo.Step{
		Kind: choreo.KindPolicy,
		Name: trimmedPolicy,
	}, func(stepCtx context.Context) error {
		stepState, hasStepState = choreo.TraceStateFromContext(stepCtx)
		return fn(stepCtx)
	})
	if err == nil && hasStepState && stepState.CurrentStepID != "" && eventID != "" {
		key := policyKey(trimmedBC, trimmedPolicy, eventID)
		if _, exists := rec.LookupTraceState(key); !exists {
			rec.BindTraceState(key, stepState)
		}
	}
	return err
}
