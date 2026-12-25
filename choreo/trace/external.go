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
	httpClassifier func(*http.Response, error) error
	webhookMatcher func(*http.Request) bool
	webhookResolve func(*http.Request) (externalName, inboundACL string)
	outboundACL    string
	inboundACL     string
	mapping        string
}

// ExternalOption configures RunExternalCall, WrapHTTPTransport, WrapHTTPClient,
// RunExternalWebhook, and ExternalWebhookMiddleware.
type ExternalOption func(*externalConfig)

// WithOutboundACL overrides the BoundaryOutboundACL sticky name recorded for outbound external
// calls (defaults to "<external> Outbound ACL").
func WithOutboundACL(name string) ExternalOption {
	return func(cfg *externalConfig) {
		cfg.outboundACL = strings.TrimSpace(name)
	}
}

// WithInboundACL overrides the BoundaryInboundACL sticky name recorded for inbound external
// callbacks or webhooks (defaults to "<external> Inbound ACL").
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

// WithHTTPOutcomeClassifier customizes how HTTP responses or transport errors from WrapHTTPTransport
// and ExternalWebhookMiddleware are recorded onto external and ACL boundary steps without altering
// the HTTP response or error observed by the application. Outbound HTTP wrappers fail on HTTP
// status >= 400 by default, while ExternalWebhookMiddleware fails on HTTP status >= 500 by default.
// Custom classifiers may normalize transport errors, but returning nil for a non-nil transport
// error still records the transport error as rejected.
func WithHTTPOutcomeClassifier(fn func(*http.Response, error) error) ExternalOption {
	return func(cfg *externalConfig) {
		if fn != nil {
			cfg.httpClassifier = fn
		}
	}
}

// WithWebhookMatcher filters which requests arriving at ExternalWebhookMiddleware are traced as
// external system callbacks (for example, matching "/webhooks/stripe" on a shared mux).
func WithWebhookMatcher(fn func(*http.Request) bool) ExternalOption {
	return func(cfg *externalConfig) {
		cfg.webhookMatcher = fn
	}
}

// WithWebhookResolver dynamically resolves externalName and inboundACL per incoming *http.Request
// in ExternalWebhookMiddleware. Returning an empty externalName bypasses external tracing.
func WithWebhookResolver(fn func(*http.Request) (externalName, inboundACL string)) ExternalOption {
	return func(cfg *externalConfig) {
		cfg.webhookResolve = fn
	}
}

func buildExternalConfig(opts []ExternalOption, defaultClassifier func(*http.Response, error) error) externalConfig {
	cfg := externalConfig{
		httpClassifier: defaultClassifier,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	return cfg
}

func defaultOutboundHTTPOutcomeClassifier(resp *http.Response, err error) error {
	if err != nil {
		return err
	}
	if resp != nil && resp.StatusCode >= http.StatusBadRequest {
		return fmt.Errorf("external HTTP status %d", resp.StatusCode)
	}
	return nil
}

func defaultInboundHTTPOutcomeClassifier(resp *http.Response, err error) error {
	if err != nil {
		return err
	}
	if resp != nil && resp.StatusCode >= http.StatusInternalServerError {
		return fmt.Errorf("external HTTP status %d", resp.StatusCode)
	}
	return nil
}

type classifiedCallError struct {
	telemetryErr error
}

func (e *classifiedCallError) Error() string {
	return e.telemetryErr.Error()
}

func classifyHTTPOutcome(classifier func(*http.Response, error) error, resp *http.Response, err error) error {
	if classifier == nil {
		return err
	}
	if clsErr := classifier(resp, err); clsErr != nil {
		return &classifiedCallError{telemetryErr: clsErr}
	}
	if err != nil {
		return &classifiedCallError{telemetryErr: err}
	}
	return nil
}

type statusResponseWriter struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
}

func (w *statusResponseWriter) WriteHeader(code int) {
	if !w.wroteHeader && (code < 100 || code >= 200 || code == http.StatusSwitchingProtocols) {
		w.status = code
		w.wroteHeader = true
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusResponseWriter) Write(p []byte) (int, error) {
	if !w.wroteHeader {
		w.status = http.StatusOK
		w.wroteHeader = true
	}
	return w.ResponseWriter.Write(p)
}

func (w *statusResponseWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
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

	err := rec.BoundedContext(bc).RunInStep(ctx, &choreo.Step{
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
	var classified *classifiedCallError
	if errors.As(err, &classified) {
		return nil
	}
	return err
}

// RunExternalCall executes fn inside a traced BoundaryOutboundACL -> KindExternal span when ctx
// carries an active trace. Use this for non-HTTP external integrations (SMTP, gRPC, SDKs) inside
// policy reactors or adapters without coupling production code to choreo.
func RunExternalCall(
	ctx context.Context,
	rec *choreo.Recorder,
	bc, externalName string,
	fn func(context.Context) error,
	opts ...ExternalOption,
) error {
	return execExternalCall(ctx, rec, bc, externalName, buildExternalConfig(opts, defaultOutboundHTTPOutcomeClassifier), fn)
}

type externalTransport struct {
	rec      *choreo.Recorder
	next     http.RoundTripper
	cfg      externalConfig
	bc       string
	external string
}

// WrapHTTPTransport wraps next to record outbound HTTP requests inside active policy/trace
// contexts as BoundaryOutboundACL -> KindExternal spans. Production HTTP clients remain oblivious of
// choreo and only receive wrapped transports in integration tests.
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
		cfg:      buildExternalConfig(opts, defaultOutboundHTTPOutcomeClassifier),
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
	if callErr := execExternalCall(req.Context(), t.rec, t.bc, t.external, t.cfg, func(extCtx context.Context) error {
		cloned := req.Clone(extCtx)
		resp, rtErr = t.next.RoundTrip(cloned)
		return classifyHTTPOutcome(t.cfg.httpClassifier, resp, rtErr)
	}); callErr != nil && rtErr == nil {
		rtErr = callErr
	}
	return resp, rtErr
}

// RunExternalWebhook opens a KindExternal -> BoundaryInboundACL root span and binds the ACL step
// so downstream CommandMiddleware dispatches automatically attribute External=externalName.
// Causal topology determines entry vs policy-dispatched commands.
func RunExternalWebhook(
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
		return errors.New("choreo/trace: RunExternalWebhook callback cannot be nil")
	}
	extName := strings.TrimSpace(externalName)
	if rec == nil || extName == "" {
		return fn(ctx)
	}
	cfg := buildExternalConfig(opts, defaultInboundHTTPOutcomeClassifier)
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

// ExternalWebhookMiddleware returns an http.Handler middleware wrapping matching inbound requests
// in RunExternalWebhook so dispatched commands link cleanly to KindExternal -> BoundaryInboundACL.
func ExternalWebhookMiddleware(
	rec *choreo.Recorder,
	bc, externalName string,
	opts ...ExternalOption,
) func(http.Handler) http.Handler {
	if rec == nil {
		return func(next http.Handler) http.Handler { return next }
	}
	cfg := buildExternalConfig(opts, defaultInboundHTTPOutcomeClassifier)
	defaultExt := strings.TrimSpace(externalName)

	return func(next http.Handler) http.Handler {
		if next == nil {
			return http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if cfg.webhookMatcher != nil && !cfg.webhookMatcher(r) {
				next.ServeHTTP(w, r)
				return
			}
			extName := defaultExt
			inACL := cfg.inboundACL
			if cfg.webhookResolve != nil {
				resolvedExt, resolvedACL := cfg.webhookResolve(r)
				extName = strings.TrimSpace(resolvedExt)
				if strings.TrimSpace(resolvedACL) != "" {
					inACL = strings.TrimSpace(resolvedACL)
				}
			}
			if extName == "" {
				next.ServeHTTP(w, r)
				return
			}
			var callOpts []ExternalOption
			if inACL != "" {
				callOpts = append(callOpts, WithInboundACL(inACL))
			}
			if cfg.mapping != "" {
				callOpts = append(callOpts, WithExternalMapping(cfg.mapping))
			}
			sw := &statusResponseWriter{ResponseWriter: w, status: http.StatusOK}
			if callErr := RunExternalWebhook(r.Context(), rec, bc, extName, func(aclCtx context.Context) error {
				next.ServeHTTP(sw, r.WithContext(aclCtx))
				resp := &http.Response{StatusCode: sw.status, Header: w.Header(), Request: r}
				return classifyHTTPOutcome(cfg.httpClassifier, resp, nil)
			}, callOpts...); callErr != nil {
				var classified *classifiedCallError
				if !errors.As(callErr, &classified) {
					http.Error(w, callErr.Error(), http.StatusInternalServerError)
					return
				}
			}
		})
	}
}
