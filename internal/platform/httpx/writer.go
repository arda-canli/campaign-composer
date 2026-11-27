package httpx

import "net/http"

// responseWriter records the status code and body size for logging and
// metrics. It stays transparent to the features handlers rely on:
// http.Flusher is implemented directly, and Unwrap exposes the original
// writer so http.ResponseController can reach Hijack, deadlines and so on.
type responseWriter struct {
	http.ResponseWriter
	status      int
	bytes       int64
	wroteHeader bool
}

// wrapWriter returns w as a *responseWriter, reusing an outer wrapper so a
// chain with several observers shares one set of counters.
func wrapWriter(w http.ResponseWriter) *responseWriter {
	if rw, ok := w.(*responseWriter); ok {
		return rw
	}
	return &responseWriter{ResponseWriter: w}
}

func (w *responseWriter) WriteHeader(code int) {
	// 1xx responses other than 101 are interim: the final status is still to
	// come, and net/http allows several of them.
	if !w.wroteHeader && (code >= 200 || code == http.StatusSwitchingProtocols) {
		w.status, w.wroteHeader = code, true
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *responseWriter) Write(b []byte) (int, error) {
	if !w.wroteHeader {
		w.status, w.wroteHeader = http.StatusOK, true
	}
	n, err := w.ResponseWriter.Write(b)
	w.bytes += int64(n)
	return n, err
}

// Flush implements http.Flusher. Flushing commits the headers, so it counts
// as an implicit 200 when nothing was written yet.
func (w *responseWriter) Flush() {
	if !w.wroteHeader {
		w.status, w.wroteHeader = http.StatusOK, true
	}
	// http.Flusher has no error result; a writer that cannot flush is simply
	// buffered, which is what the handler would get without us as well.
	_ = http.NewResponseController(w.ResponseWriter).Flush()
}

// Unwrap lets http.ResponseController reach the underlying writer.
func (w *responseWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// finalStatus is the status the client will see: net/http sends 200 when a
// handler returns without writing anything.
func (w *responseWriter) finalStatus() int {
	if !w.wroteHeader {
		return http.StatusOK
	}
	return w.status
}
