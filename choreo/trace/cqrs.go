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
	rejectionFunc     func(error) bool
	actorExtractor    func(context.Context) string
	externalExtractor func(context.Context) string
	forcePublic       bool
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

// WithPublicCommands forces every command observed by this middleware to be marked PublicCommand.
// Root commands (with no causal parent) are already marked PublicCommand automatically by
// choreo.Recorder, so only pass WithPublicCommands on public ingress command buses (for example,
// when wrapped under an HTTP boundary span). Do not enable it on buses shared with downstream
// policy or reactor dispatches, which must remain internal (PublicCommand=false, actor-less).
func WithPublicCommands() CommandOption {
	return func(cfg *commandConfig) {
		cfg.forcePublic = true
	}
}

// WithRejectionClassifier customizes how non-nil errors are categorized in step metadata.
func WithRejectionClassifier(fn func(error) bool) CommandOption {
	return func(cfg *commandConfig) {
		if fn != nil {
			cfg.rejectionFunc = fn
		}
	}
}

// WithActorExtractor registers an edge-context extractor populating Step.Actor ONLY for
// root public commands (where active causal state has no parent step). Automated downstream
// policy commands remain actor-less.
func WithActorExtractor(fn func(context.Context) string) CommandOption {
	return func(cfg *commandConfig) {
		if fn != nil {
			cfg.actorExtractor = fn
		}
	}
}

// WithExternalExtractor registers an edge-context extractor populating Step.External (and marking
// PublicCommand=true) when a command is dispatched at a flow root or directly underneath a
// BoundaryInboundACL started by RunExternalWebhook / ExternalWebhookMiddleware.
func WithExternalExtractor(fn func(context.Context) string) CommandOption {
	return func(cfg *commandConfig) {
		if fn != nil {
			cfg.externalExtractor = fn
		}
	}
}

// CommandMiddleware returns a command.Middleware recording each command execution into rec
// under bounded context bc. Mount it immediately inside command.ObservabilityMiddleware and
// outside RetryMiddleware so Obs.CommandID links cleanly to appended events.
func CommandMiddleware(rec *choreo.Recorder, bc string, opts ...CommandOption) command.Middleware {
	return RoutedCommandMiddleware(rec, func(any) string { return bc }, opts...)
}

// RoutedCommandMiddleware returns a command.Middleware resolving each dispatched command's
// bounded context via resolveBC before recording execution into rec. Use it when multiple
// bounded contexts share a single *command.Bus.
func RoutedCommandMiddleware(
	rec *choreo.Recorder,
	resolveBC func(cmd any) string,
	opts ...CommandOption,
) command.Middleware {
	if rec == nil {
		return func(next command.UntypedFunc) command.UntypedFunc { return next }
	}
	cfg := commandConfig{
		namer:         defaultCommandName,
		rejectionFunc: command.IsRejected,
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
			resolvedCtx, step := buildCommandStep(ctx, rec, cfg, cmd)
			return rec.BoundedContext(bc).RunInStep(resolvedCtx, step, func(stepCtx context.Context) error {
				execErr := next(stepCtx, cmd)
				if execErr != nil && cfg.rejectionFunc != nil && cfg.rejectionFunc(execErr) {
					if parentState, ok := choreo.TraceStateFromContext(resolvedCtx); ok && parentState.CurrentStepID != "" {
						rec.MarkChildRejected(parentState.CurrentStepID)
					}
				}
				return execErr
			})
		}
	}
}

func buildCommandStep(
	ctx context.Context,
	rec *choreo.Recorder,
	cfg commandConfig,
	cmd any,
) (context.Context, *choreo.Step) {
	resolvedCtx := resolveContextForCommand(ctx, rec)
	obs, _ := cqrs.ObservabilityFromContext(resolvedCtx)
	state, hasState := choreo.TraceStateFromContext(resolvedCtx)

	stepID := uuid.New().String()
	traceID := firstNonEmpty(state.TraceID, obs.TraceID, uuid.New().String())
	flowKey := state.FlowKey

	if obs.CommandID != "" {
		rec.BindCorrelation(cmdKey(obs.CommandID), stepID)
		rec.BindTraceState(cmdKey(obs.CommandID), choreo.TraceState{
			TraceID:       traceID,
			CurrentStepID: stepID,
			FlowKey:       flowKey,
		})
	}

	var meta map[string]any
	if obs.CommandID != "" {
		meta = map[string]any{"commandId": obs.CommandID}
	}

	var actor string
	if cfg.actorExtractor != nil && state.CurrentStepID == "" {
		actor = strings.TrimSpace(cfg.actorExtractor(resolvedCtx))
	}

	var external string
	isInboundACL := false
	if state.CurrentStepID != "" {
		if boundExt, ok := rec.LookupCorrelation(extACLKey(state.CurrentStepID)); ok && boundExt != "" {
			external = boundExt
			isInboundACL = true
		}
	}
	if cfg.externalExtractor != nil && (state.CurrentStepID == "" || isInboundACL) {
		if ext := strings.TrimSpace(cfg.externalExtractor(resolvedCtx)); ext != "" {
			external = ext
		}
	}

	step := &choreo.Step{
		StepID:        stepID,
		Kind:          choreo.KindCommand,
		Name:          cfg.namer(cmd),
		FlowKey:       flowKey,
		Actor:         actor,
		External:      external,
		PublicCommand: cfg.forcePublic || external != "",
		Metadata:      meta,
	}
	if !hasState || state.TraceID == "" {
		resolvedCtx = choreo.WithTraceState(resolvedCtx, choreo.TraceState{
			TraceID:       traceID,
			CurrentStepID: state.CurrentStepID,
			FlowKey:       flowKey,
		})
	}
	return resolvedCtx, step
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
