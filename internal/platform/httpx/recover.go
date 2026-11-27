package httpx

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"runtime/debug"
)

// Recover turns a panic in a handler into a 500 problem response and logs the
// panic value and stack. The panic value is never sent to the client.
//
// http.ErrAbortHandler is passed on untouched: it is how a handler asks
// net/http to drop the connection quietly. If the response had already begun,
// a problem document would corrupt it, so the connection is aborted instead.
func Recover(log *slog.Logger) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			rw := wrapWriter(w)
			defer func() {
				rec := recover()
				if rec == nil {
					return
				}
				if err, ok := rec.(error); ok && errors.Is(err, http.ErrAbortHandler) {
					panic(rec)
				}
				log.ErrorContext(r.Context(), "panic serving request",
					slog.String("panic", fmt.Sprint(rec)),
					slog.String("stack", string(debug.Stack())),
				)
				if rw.wroteHeader {
					panic(http.ErrAbortHandler)
				}
				rw.Header().Del("Content-Length")
				WriteProblem(rw, r, Problem{
					Status: http.StatusInternalServerError,
					Title:  http.StatusText(http.StatusInternalServerError),
					Detail: "an unexpected error occurred",
					Code:   "internal_error",
				})
			}()
			next.ServeHTTP(rw, r)
		})
	}
}
