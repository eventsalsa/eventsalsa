package trace

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"eventsalsa.dev/choreo"
)

func extACLKey(stepID string) string {
	return "extacl:" + strings.TrimSpace(stepID)
}

type externalConfig struct {
	outboundACL string
	inboundACL  string
	mapping     string
}

// ExternalOption configures RunExternalCall and RunInboundExternal.
type ExternalOption func(*externalConfig)

// WithOutboundACL overrides the BoundaryOutboundACL sticky name recorded for outbound external
// calls (defaults to "<external> Outbound ACL").
func WithOutboundACL(name string) ExternalOption {
	return func(cfg *externalConfig) {
		cfg.outboundACL = strings.TrimSpace(name)
	}
}

// WithInboundACL overrides the BoundaryInboundACL sticky name recorded for inbound external
// deliveries or callbacks (defaults to "<external> Inbound ACL").
func WithInboundACL(name string) ExternalOption {
	return func(cfg *externalConfig) {
		cfg.inboundACL = strings.TrimSpace(name)
	}
}

// WithExternalMapping sets an optional human-readable translation mapping note on the ACL boundary.
func WithExternalMapping(mapping string) ExternalOption {
	return func(cfg *externalConfig) {
		cfg.mapping = strings.TrimSpace(mapping)
	}
}

func buildExternalConfig(opts []ExternalOption) externalConfig {
	var cfg externalConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	return cfg
}

func hasActiveTrace(ctx context.Context) bool {
	state, ok := choreo.TraceStateFromContext(ctx)
	if !ok {
		return false
	}
	return state.CurrentStepID != "" || state.TraceID != "" || state.FlowKey != ""
}

func runStepWithPanicOutcome(
	ctx context.Context,
	rec *choreo.Recorder,
	bc string,
	step *choreo.Step,
	fn func(context.Context) error,
) error {
	var panicked bool
	var panicVal any
	err := rec.BoundedContext(bc).RunInStep(ctx, step, func(stepCtx context.Context) (innerErr error) {
		defer func() {
			if r := recover(); r != nil {
				panicked = true
				panicVal = r
				innerErr = errors.New(fmt.Sprint(r))
			}
		}()
		return fn(stepCtx)
	})
	if panicked {
		panic(panicVal)
	}
	return err
}

// RunExternalCall is a thin test-seam decorator around a production-wired outbound gateway port.
// Production owns all transport, authentication, status and error interpretation, and ACL
// translation. When ctx carries an active trace, RunExternalCall executes fn inside a
// BoundaryOutboundACL -> KindExternal span. Passing nil for rec, a blank externalName, or an
// untraced ctx invokes fn without emitting spans; passing nil for fn returns an error.
func RunExternalCall(
	ctx context.Context,
	rec *choreo.Recorder,
	bc, externalName string,
	fn func(context.Context) error,
	opts ...ExternalOption,
) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if fn == nil {
		return errors.New("choreo/trace: external call callback cannot be nil")
	}
	extName := strings.TrimSpace(externalName)
	if rec == nil || extName == "" || !hasActiveTrace(ctx) {
		return fn(ctx)
	}

	cfg := buildExternalConfig(opts)
	outACL := cfg.outboundACL
	if outACL == "" {
		outACL = extName + " Outbound ACL"
	}
	mapping := cfg.mapping
	if mapping == "" {
		mapping = fmt.Sprintf("%s -> %s", bc, extName)
	}

	return runStepWithPanicOutcome(ctx, rec, bc, &choreo.Step{
		Kind:         choreo.KindBoundary,
		BoundaryRole: choreo.BoundaryOutboundACL,
		Name:         outACL,
		External:     extName,
		Mapping:      mapping,
	}, func(aclCtx context.Context) error {
		return runStepWithPanicOutcome(aclCtx, rec, "", &choreo.Step{
			Kind: choreo.KindExternal,
			Name: extName,
		}, fn)
	})
}

// RunInboundExternal is a thin test-seam decorator around a production-wired inbound ingress
// adapter. Production owns all transport, authentication, status and error interpretation, and ACL
// translation. RunInboundExternal executes fn inside a KindExternal -> BoundaryInboundACL span and
// binds the ACL step so commands dispatched directly inside fn automatically attribute
// Step.External = externalName via CommandMiddleware. Passing nil for rec or a blank externalName
// invokes fn without emitting spans; passing nil for fn returns an error. Causal topology
// determines entry vs policy-dispatched commands.
func RunInboundExternal(
	ctx context.Context,
	rec *choreo.Recorder,
	bc, externalName string,
	fn func(context.Context) error,
	opts ...ExternalOption,
) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if fn == nil {
		return errors.New("choreo/trace: inbound external callback cannot be nil")
	}
	extName := strings.TrimSpace(externalName)
	if rec == nil || extName == "" {
		return fn(ctx)
	}

	cfg := buildExternalConfig(opts)
	inACL := cfg.inboundACL
	if inACL == "" {
		inACL = extName + " Inbound ACL"
	}
	mapping := cfg.mapping
	if mapping == "" {
		mapping = fmt.Sprintf("%s -> %s", extName, bc)
	}

	return runStepWithPanicOutcome(ctx, rec, "", &choreo.Step{
		Kind: choreo.KindExternal,
		Name: extName,
	}, func(extCtx context.Context) error {
		return runStepWithPanicOutcome(extCtx, rec, bc, &choreo.Step{
			Kind:         choreo.KindBoundary,
			BoundaryRole: choreo.BoundaryInboundACL,
			Name:         inACL,
			External:     extName,
			Mapping:      mapping,
		}, func(aclCtx context.Context) error {
			if st, ok := choreo.TraceStateFromContext(aclCtx); ok && st.CurrentStepID != "" {
				rec.BindCorrelation(extACLKey(st.CurrentStepID), extName)
			}
			return fn(aclCtx)
		})
	})
}
