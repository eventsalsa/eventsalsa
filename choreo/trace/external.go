package trace

import (
	"context"
	"errors"
	"fmt"
	"net/http"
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

// ExternalOption configures RunExternalCall, RunInboundExternal, WrapHTTPTransport, and
// WrapHTTPClient.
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

func execExternalCall(
	ctx context.Context,
	rec *choreo.Recorder,
	bc, externalName string,
	cfg externalConfig,
	fn func(context.Context) error,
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

	outACL := cfg.outboundACL
	if outACL == "" {
		outACL = extName + " Outbound ACL"
	}
	mapping := cfg.mapping
	if mapping == "" {
		mapping = fmt.Sprintf("%s -> %s", bc, extName)
	}

	return rec.BoundedContext(bc).RunInStep(ctx, &choreo.Step{
		Kind:         choreo.KindBoundary,
		BoundaryRole: choreo.BoundaryOutboundACL,
		Name:         outACL,
		External:     extName,
		Mapping:      mapping,
	}, func(aclCtx context.Context) error {
		return rec.BoundedContext("").RunInStep(aclCtx, &choreo.Step{
			Kind: choreo.KindExternal,
			Name: extName,
		}, fn)
	})
}

// RunExternalCall executes fn inside a traced BoundaryOutboundACL -> KindExternal span when ctx
// carries an active trace. Passing nil for rec or a blank externalName invokes fn without emitting
// spans.
func RunExternalCall(
	ctx context.Context,
	rec *choreo.Recorder,
	bc, externalName string,
	fn func(context.Context) error,
	opts ...ExternalOption,
) error {
	return execExternalCall(ctx, rec, bc, externalName, buildExternalConfig(opts), fn)
}

// RunInboundExternal executes fn inside a KindExternal -> BoundaryInboundACL span and binds the
// ACL step so commands dispatched directly inside fn automatically attribute
// Step.External = externalName via CommandMiddleware. Passing nil for rec or a blank externalName
// invokes fn without emitting spans. Causal topology determines entry vs policy-dispatched
// commands.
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

	return rec.BoundedContext("").RunInStep(ctx, &choreo.Step{
		Kind: choreo.KindExternal,
		Name: extName,
	}, func(extCtx context.Context) error {
		return rec.BoundedContext(bc).RunInStep(extCtx, &choreo.Step{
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

type externalTransport struct {
	rec      *choreo.Recorder
	next     http.RoundTripper
	cfg      externalConfig
	bc       string
	external string
}

// WrapHTTPTransport wraps next as an outbound HTTP adapter over RunExternalCall, recording calls
// inside active trace contexts as BoundaryOutboundACL -> KindExternal spans. Calls with a
// transport error or HTTP status >= 400 are recorded as rejected while returning the exact
// (resp, err) to the caller.
func WrapHTTPTransport(
	rec *choreo.Recorder,
	bc, externalName string,
	next http.RoundTripper,
	opts ...ExternalOption,
) http.RoundTripper {
	if next == nil {
		next = http.DefaultTransport
	}
	if rec == nil || strings.TrimSpace(externalName) == "" {
		return next
	}
	return &externalTransport{
		rec:      rec,
		bc:       bc,
		external: strings.TrimSpace(externalName),
		cfg:      buildExternalConfig(opts),
		next:     next,
	}
}

// WrapHTTPClient returns a shallow clone of client whose Transport is wrapped by WrapHTTPTransport,
// leaving client unchanged. If client is nil, a default http.Client is cloned and wrapped.
func WrapHTTPClient(
	rec *choreo.Recorder,
	bc, externalName string,
	client *http.Client,
	opts ...ExternalOption,
) *http.Client {
	var clone http.Client
	if client != nil {
		clone = *client
	}
	clone.Transport = WrapHTTPTransport(rec, bc, externalName, clone.Transport, opts...)
	return &clone
}

func (t *externalTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if t == nil || t.next == nil {
		return nil, errors.New("choreo/trace: wrapped RoundTripper cannot be nil")
	}
	if req == nil || !hasActiveTrace(req.Context()) {
		return t.next.RoundTrip(req)
	}

	var resp *http.Response
	var rtErr error
	var syntheticStatusErr bool
	callErr := execExternalCall(req.Context(), t.rec, t.bc, t.external, t.cfg, func(extCtx context.Context) error {
		cloned := req.Clone(extCtx)
		resp, rtErr = t.next.RoundTrip(cloned)
		if rtErr != nil {
			return rtErr
		}
		if resp != nil && resp.StatusCode >= http.StatusBadRequest {
			syntheticStatusErr = true
			return fmt.Errorf("external HTTP status %d", resp.StatusCode)
		}
		return nil
	})
	if callErr != nil && !syntheticStatusErr && rtErr == nil {
		rtErr = callErr
	}
	return resp, rtErr
}
