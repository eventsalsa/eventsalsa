package choreo

import (
	"net/http"
	"strings"
	"uuid"
)

const (
	// HeaderFlow labels an optional logical scenario key propagated by E2E tests.
	HeaderFlow = "X-Choreo-Flow"
	// HeaderTraceID optionally carries upstream choreography trace identity over HTTP hops.
	HeaderTraceID = "X-Choreo-Trace-Id"
	// HeaderParentStepID optionally carries upstream choreography parent step identity over HTTP hops.
	HeaderParentStepID = "X-Choreo-Parent-Id"
)

// HTTPMiddleware wraps next to propagate TraceState onto r.Context() without emitting separate
// transport nodes, annotating root commands dispatched during the request with the matched
// HTTP route as metadata.entrypoint.
func HTTPMiddleware(rec *Recorder, _ string, next http.Handler) http.Handler {
	if rec == nil || next == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		state, _ := TraceStateFromContext(ctx)
		if flow := strings.TrimSpace(r.Header.Get(HeaderFlow)); flow != "" {
			state.FlowKey = flow
		}
		if hdrTrace := strings.TrimSpace(r.Header.Get(HeaderTraceID)); hdrTrace != "" && state.TraceID == "" {
			state.TraceID = hdrTrace
		}
		if hdrParent := strings.TrimSpace(r.Header.Get(HeaderParentStepID)); hdrParent != "" && state.CurrentStepID == "" {
			state.CurrentStepID = hdrParent
		}
		if state.TraceID == "" {
			state.TraceID = uuid.New().String()
		}

		reqForMux := r.WithContext(WithTraceState(ctx, state))
		next.ServeHTTP(w, reqForMux)
		if route := formatHTTPRoute(reqForMux); route != "" {
			rec.annotateTraceEntrypoint(state.TraceID, route)
		}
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
