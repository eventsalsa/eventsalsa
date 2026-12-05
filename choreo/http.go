package choreo

import (
	"net/http"
	"strings"
)

const (
	// HeaderFlow labels an optional logical scenario key propagated by E2E tests.
	HeaderFlow = "X-Choreo-Flow"
	// HeaderTraceID optionally carries upstream choreography trace identity over HTTP hops.
	HeaderTraceID = "X-Choreo-Trace-Id"
	// HeaderParentStepID optionally carries upstream choreography parent step identity over HTTP hops.
	HeaderParentStepID = "X-Choreo-Parent-Id"
)

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (sr *statusRecorder) WriteHeader(code int) {
	sr.status = code
	sr.ResponseWriter.WriteHeader(code)
}

func (sr *statusRecorder) Write(p []byte) (int, error) {
	if sr.status == 0 {
		sr.status = http.StatusOK
	}
	return sr.ResponseWriter.Write(p)
}

func (sr *statusRecorder) Unwrap() http.ResponseWriter {
	return sr.ResponseWriter
}

// HTTPMiddleware wraps next to record HTTP requests into bounded context bc as KindEndpoint
// spans, forwarding TraceState onto r.Context().
func HTTPMiddleware(rec *Recorder, bc string, next http.Handler) http.Handler {
	if rec == nil || next == nil {
		return next
	}
	bcHandle := rec.BoundedContext(bc)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		state, hasState := TraceStateFromContext(ctx)
		if flow := strings.TrimSpace(r.Header.Get(HeaderFlow)); flow != "" {
			state.FlowKey = flow
			hasState = true
		}
		if hdrTrace := strings.TrimSpace(r.Header.Get(HeaderTraceID)); hdrTrace != "" && state.TraceID == "" {
			state.TraceID = hdrTrace
			hasState = true
		}
		if hdrParent := strings.TrimSpace(r.Header.Get(HeaderParentStepID)); hdrParent != "" && state.CurrentStepID == "" {
			state.CurrentStepID = hdrParent
			hasState = true
		}
		if hasState {
			ctx = WithTraceState(ctx, state)
		}

		sr := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		step := &Step{
			Kind:       KindEndpoint,
			Name:       formatHTTPRoute(r),
			IsEndpoint: true,
			Metadata: map[string]any{
				"method": r.Method,
				"path":   r.URL.Path,
			},
		}
		parent, hasParent := TraceStateFromContext(ctx)
		raw, nextState := bcHandle.buildStepRawNode(parent, hasParent, step)
		rec.appendOrUpdate(&raw)

		reqForMux := r.WithContext(WithTraceState(ctx, nextState))
		next.ServeHTTP(sr, reqForMux)
		// http.ServeMux assigns Pattern on reqForMux during ServeHTTP (Go 1.22+).
		if resolved := formatHTTPRoute(reqForMux); resolved != "" {
			raw.Name = resolved
		}
		if sr.status >= http.StatusBadRequest {
			raw.Outcome = OutcomeRejected
			raw.Error = statusError(sr.status).Error()
		} else {
			raw.Outcome = OutcomeSucceeded
		}
		rec.appendOrUpdate(&raw)
	})
}

func formatHTTPRoute(r *http.Request) string {
	pattern := strings.TrimSpace(r.Pattern)
	if pattern != "" {
		if strings.Contains(pattern, " ") {
			return pattern
		}
		return r.Method + " " + pattern
	}
	return r.Method + " " + r.URL.Path
}

type httpStatusErr int

func (e httpStatusErr) Error() string {
	return "http " + http.StatusText(int(e))
}

func statusError(code int) error {
	return httpStatusErr(code)
}
