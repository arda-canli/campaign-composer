package httpx_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/arda-canli/campaign-composer/internal/platform/httpx"
)

func TestChainAppliesFirstMiddlewareOutermost(t *testing.T) {
	var order []string
	mw := func(name string) httpx.Middleware {
		return func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				order = append(order, name+" in")
				next.ServeHTTP(w, r)
				order = append(order, name+" out")
			})
		}
	}
	h := httpx.Chain(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		order = append(order, "handler")
	}), mw("a"), mw("b"))

	h.ServeHTTP(httptest.NewRecorder(), newRequest(t, http.MethodGet, "/", nil))

	want := "a in,b in,handler,b out,a out"
	if got := strings.Join(order, ","); got != want {
		t.Errorf("order = %s, want %s", got, want)
	}
}

func TestRequestIDAcceptsValidIncomingIDAndEchoesIt(t *testing.T) {
	var seen string
	h := httpx.Chain(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		seen = httpx.RequestIDFrom(r.Context())
	}), httpx.RequestID())

	for _, id := range []string{"abc-123", "req_1.2", strings.Repeat("a", 64), "A"} {
		rec := httptest.NewRecorder()
		r := newRequest(t, http.MethodGet, "/", nil)
		r.Header.Set("X-Request-ID", id)
		h.ServeHTTP(rec, r)

		if seen != id {
			t.Errorf("ctx id = %q, want %q", seen, id)
		}
		if got := rec.Header().Get("X-Request-ID"); got != id {
			t.Errorf("response id = %q, want %q", got, id)
		}
	}
}

func TestRequestIDReplacesInvalidIncomingID(t *testing.T) {
	var seen string
	h := httpx.Chain(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		seen = httpx.RequestIDFrom(r.Context())
	}), httpx.RequestID())

	invalid := []string{
		"",
		"has space",
		"semi;colon",
		"über",
		"new\tline",
		strings.Repeat("a", 65),
		"<script>",
	}
	generated := map[string]bool{}
	for _, bad := range invalid {
		rec := httptest.NewRecorder()
		r := newRequest(t, http.MethodGet, "/", nil)
		r.Header.Set("X-Request-ID", bad)
		h.ServeHTTP(rec, r)

		if seen == bad {
			t.Errorf("invalid id %q was accepted", bad)
		}
		if !validID(seen) {
			t.Errorf("generated id %q does not match ^[A-Za-z0-9._-]{1,64}$", seen)
		}
		if got := rec.Header().Get("X-Request-ID"); got != seen {
			t.Errorf("response id = %q, ctx id = %q; want equal", got, seen)
		}
		generated[seen] = true
	}
	if len(generated) != len(invalid) {
		t.Errorf("generated ids are not unique: %v", generated)
	}
}

func TestRequestIDGeneratedWhenHeaderMissing(t *testing.T) {
	h := httpx.RequestID()(http.HandlerFunc(ok))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, newRequest(t, http.MethodGet, "/", nil))
	if id := rec.Header().Get("X-Request-ID"); !validID(id) {
		t.Errorf("generated id = %q", id)
	}
}

func TestRequestIDAttachesToLogContext(t *testing.T) {
	buf, records := newLogger(t)
	log := jsonLogger(buf)
	h := httpx.Chain(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		log.InfoContext(r.Context(), "inside handler")
	}), httpx.RequestID())

	r := newRequest(t, http.MethodGet, "/", nil)
	r.Header.Set("X-Request-ID", "req-42")
	h.ServeHTTP(httptest.NewRecorder(), r)

	if got := records()[0]["request_id"]; got != "req-42" {
		t.Errorf("request_id = %v, want req-42", got)
	}
}

func TestRequestIDFromEmptyContext(t *testing.T) {
	if got := httpx.RequestIDFrom(context.Background()); got != "" {
		t.Errorf("RequestIDFrom = %q, want empty", got)
	}
}

func validID(s string) bool {
	if len(s) < 1 || len(s) > 64 {
		return false
	}
	for _, c := range s {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '.', c == '_', c == '-':
		default:
			return false
		}
	}
	return true
}
