package trace

import (
	"context"
	"reflect"
	"strings"
	"uuid"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/cqrs"
	"eventsalsa.dev/cqrs/command"
)

type commandConfig struct {
	namer             func(any) string
	actorExtractor    func(context.Context) string
	externalExtractor func(context.Context) string
}

// CommandOption configures CommandMiddleware.
type CommandOption func(*commandConfig)

// WithCommandNamer overrides the default struct-name extractor for command steps.
func WithCommandNamer(fn func(cmd any) string) CommandOption {
	return func(cfg *commandConfig) {
		if fn != nil {
			cfg.namer = fn
		}
	}
}

// WithActorExtractor registers an edge-context extractor populating Step.Actor ONLY for
// root entry commands (where active causal state has no parent step). Automated downstream
// policy commands remain actor-less.
func WithActorExtractor(fn func(context.Context) string) CommandOption {
	return func(cfg *commandConfig) {
		if fn != nil {
			cfg.actorExtractor = fn
		}
	}
}

// WithExternalExtractor registers an edge-context extractor populating Step.External when a
// command is dispatched at a flow root or directly underneath a BoundaryInboundACL started by
// RunExternalWebhook / ExternalWebhookMiddleware. Causal topology determines entry vs
// policy-dispatched commands.
func WithExternalExtractor(fn func(context.Context) string) CommandOption {
	return func(cfg *commandConfig) {
		if fn != nil {
			cfg.externalExtractor = fn
		}
	}
}

// CommandMiddleware returns a command.Middleware recording each command execution into rec
// under bounded context bc. It must be mounted inside command.ObservabilityMiddleware and
// outside RetryMiddleware so each obs.CommandID binds once and links cleanly to appended events.
func CommandMiddleware(rec *choreo.Recorder, bc string, opts ...CommandOption) command.Middleware {
	return RoutedCommandMiddleware(rec, func(any) string { return bc }, opts...)
}

// RoutedCommandMiddleware returns a command.Middleware resolving each dispatched command's
// bounded context via resolveBC before recording execution into rec. Use it when multiple
// bounded contexts share a single *command.Bus. It must be mounted inside
// command.ObservabilityMiddleware and outside RetryMiddleware so each obs.CommandID binds once
// and links cleanly to appended events.
func RoutedCommandMiddleware(
	rec *choreo.Recorder,
	resolveBC func(cmd any) string,
	opts ...CommandOption,
) command.Middleware {
	if rec == nil {
		return func(next command.UntypedFunc) command.UntypedFunc { return next }
	}
	cfg := commandConfig{
		namer: defaultCommandName,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	return func(next command.UntypedFunc) command.UntypedFunc {
		return func(ctx context.Context, cmd any) error {
			bc := ""
			if resolveBC != nil {
				bc = resolveBC(cmd)
			}
			resolvedCtx, step, passOrigCtx := buildCommandStep(ctx, rec, cfg, cmd)
			return rec.BoundedContext(bc).RunInStep(resolvedCtx, step, func(stepCtx context.Context) error {
				nextCtx := stepCtx
				if passOrigCtx {
					nextCtx = ctx
				}
				return next(nextCtx, cmd)
			})
		}
	}
}

func resolveCommandExternal(
	ctx context.Context,
	rec *choreo.Recorder,
	cfg commandConfig,
	state choreo.TraceState,
) (external string, isInboundACL bool) {
	if state.CurrentStepID != "" {
		if boundExt, ok := rec.LookupCorrelation(extACLKey(state.CurrentStepID)); ok && boundExt != "" {
			external = boundExt
			isInboundACL = true
		}
	}
	if cfg.externalExtractor != nil && (state.CurrentStepID == "" || isInboundACL) {
		if ext := strings.TrimSpace(cfg.externalExtractor(ctx)); ext != "" {
			external = ext
		}
	}
	return external, isInboundACL
}

func buildCommandStep(
	ctx context.Context,
	rec *choreo.Recorder,
	cfg commandConfig,
	cmd any,
) (context.Context, *choreo.Step, bool) {
	resolvedCtx := resolveContextForCommand(ctx, rec)
	obs, _ := cqrs.ObservabilityFromContext(resolvedCtx)
	state, hasState := choreo.TraceStateFromContext(resolvedCtx)

	external, isInboundACL := resolveCommandExternal(resolvedCtx, rec, cfg, state)
	stepID := uuid.New().String()
	flowKey := state.FlowKey
	obsTraceID := strings.TrimSpace(obs.TraceID)

	var traceID string
	var passOrigCtx bool
	switch {
	case obsTraceID != "":
		traceID = obsTraceID
	case isInboundACL:
		traceID = state.TraceID
	default:
		passOrigCtx = true
	}

	var meta map[string]any
	if obs.CommandID != "" {
		meta = map[string]any{"commandId": obs.CommandID}
		key := cmdKey(obs.CommandID)
		if _, exists := rec.LookupCorrelation(key); !exists {
			rec.BindCorrelation(key, stepID)
		}
		if traceID != "" {
			if _, exists := rec.LookupTraceState(key); !exists {
				rec.BindTraceState(key, choreo.TraceState{
					TraceID:       traceID,
					CurrentStepID: stepID,
					FlowKey:       flowKey,
				})
			}
		}
	}

	var actor string
	if cfg.actorExtractor != nil && state.CurrentStepID == "" && strings.TrimSpace(obs.CausationID) == "" {
		actor = strings.TrimSpace(cfg.actorExtractor(resolvedCtx))
	}

	step := &choreo.Step{
		StepID:   stepID,
		Kind:     choreo.KindCommand,
		Name:     cfg.namer(cmd),
		FlowKey:  flowKey,
		Actor:    actor,
		External: external,
		Metadata: meta,
	}
	if !passOrigCtx && traceID != "" && (!hasState || state.TraceID != traceID) {
		resolvedCtx = choreo.WithTraceState(resolvedCtx, choreo.TraceState{
			TraceID:       traceID,
			CurrentStepID: state.CurrentStepID,
			FlowKey:       flowKey,
		})
	}
	return resolvedCtx, step, passOrigCtx
}

func defaultCommandName(cmd any) string {
	if cmd == nil {
		return "UnknownCommand"
	}
	t := reflect.TypeOf(cmd)
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if name := strings.TrimSpace(t.Name()); name != "" {
		return name
	}
	return t.String()
}
