// Package httpx holds the HTTP plumbing shared by every service: server
// lifecycle, middleware, strict JSON decoding and RFC 9457 problem responses.
package httpx

import "net/http"

// Middleware wraps a handler with cross-cutting behaviour.
type Middleware func(http.Handler) http.Handler

// Chain applies m to h so that m[0] is the outermost middleware (it sees the
// request first and the response last).
//
// Chain also wraps h itself to record which ServeMux pattern matched. h should
// be the mux (or a handler that dispatches to it without copying the request),
// because the mux stores the pattern on the request value it receives. Doing
// the capture here, at the innermost point, is what lets Observe report the
// route no matter where it sits in m: middleware that calls r.WithContext
// hands the mux a copy, and the outer layers would otherwise never see the
// pattern.
func Chain(h http.Handler, m ...Middleware) http.Handler {
	h = captureRoute(h)
	for i := len(m) - 1; i >= 0; i-- {
		h = m[i](h)
	}
	return h
}
