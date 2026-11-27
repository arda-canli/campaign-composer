package httpx

import (
	"bytes"
	"encoding/json"
	"net/http"
)

const (
	jsonContentType    = "application/json"
	problemContentType = "application/problem+json"
)

// FieldError describes one invalid field in a request.
type FieldError struct {
	Field   string `json:"field"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Problem is an RFC 9457 problem details document, extended with a stable
// machine-readable Code and per-field Errors.
type Problem struct {
	Type     string       `json:"type,omitempty"`
	Title    string       `json:"title"`
	Status   int          `json:"status"`
	Detail   string       `json:"detail,omitempty"`
	Instance string       `json:"instance,omitempty"`
	Code     string       `json:"code,omitempty"`
	Errors   []FieldError `json:"errors,omitempty"`
}

// WriteProblem writes p as application/problem+json. Empty fields get
// defaults: Type "about:blank", Title the status text, Instance the request ID
// (so a client's bug report can be matched to a log line), and a Status
// outside 100-599 becomes 500.
func WriteProblem(w http.ResponseWriter, r *http.Request, p Problem) {
	if p.Status < 100 || p.Status > 599 {
		p.Status = http.StatusInternalServerError
	}
	if p.Type == "" {
		p.Type = "about:blank"
	}
	if p.Title == "" {
		p.Title = http.StatusText(p.Status)
	}
	if p.Instance == "" && r != nil {
		p.Instance = RequestIDFrom(r.Context())
	}
	writeJSON(w, p.Status, problemContentType, p)
}

// WriteJSON writes v as a JSON response with the given status. The value is
// encoded before anything is sent, so an unencodable value yields a clean 500
// instead of a truncated 2xx body.
func WriteJSON(w http.ResponseWriter, status int, v any) {
	writeJSON(w, status, jsonContentType, v)
}

func writeJSON(w http.ResponseWriter, status int, contentType string, v any) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	// API consumers are programs; HTML-escaping & < > only makes text harder
	// to read.
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		w.Header().Set("Content-Type", problemContentType)
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"type":"about:blank","title":"Internal Server Error","status":500}` + "\n"))
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.WriteHeader(status)
	_, _ = w.Write(buf.Bytes())
}
