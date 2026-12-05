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
	namer         func(any) string
	rejectionFunc func(error) bool
	forcePublic   bool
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

// WithPublicCommands forces commands observed by this middleware to be marked PublicCommand.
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

// CommandMiddleware returns a command.Middleware recording each command execution into rec
// under bounded context bc. Mount it immediately inside command.ObservabilityMiddleware and
// outside RetryMiddleware so Obs.CommandID links cleanly to appended events.
func CommandMiddleware(rec *choreo.Recorder, bc string, opts ...CommandOption) command.Middleware {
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

	bcHandle := rec.BoundedContext(bc)
	return func(next command.UntypedFunc) command.UntypedFunc {
		return func(ctx context.Context, cmd any) error {
			resolvedCtx := resolveContextForCommand(ctx, rec)
			obs, _ := cqrs.ObservabilityFromContext(resolvedCtx)
			state, hasState := choreo.TraceStateFromContext(resolvedCtx)

			stepID := uuid.New().String()
			traceID := state.TraceID
			if traceID == "" {
				traceID = obs.TraceID
			}
			if traceID == "" {
				traceID = uuid.New().String()
			}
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

			step := &choreo.Step{
				StepID:        stepID,
				Kind:          choreo.KindCommand,
				Name:          cfg.namer(cmd),
				FlowKey:       flowKey,
				PublicCommand: cfg.forcePublic,
				Metadata:      meta,
			}
			if !hasState || state.TraceID == "" {
				resolvedCtx = choreo.WithTraceState(resolvedCtx, choreo.TraceState{
					TraceID:       traceID,
					CurrentStepID: state.CurrentStepID,
					FlowKey:       flowKey,
					IsEndpoint:    state.IsEndpoint,
				})
			}

			err := bcHandle.RunInStep(resolvedCtx, step, func(stepCtx context.Context) error {
				execErr := next(stepCtx, cmd)
				if execErr != nil && cfg.rejectionFunc != nil && cfg.rejectionFunc(execErr) && state.CurrentStepID != "" {
					rec.MarkChildRejected(state.CurrentStepID)
				}
				return execErr
			})
			return err
		}
	}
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
