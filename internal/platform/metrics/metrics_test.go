package metrics_test

import (
	"context"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/arda-canli/campaign-composer/internal/platform/httpx"
	"github.com/arda-canli/campaign-composer/internal/platform/metrics"
)

func ok(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) }

func newMux() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /items/{id}", ok)
	mux.HandleFunc("POST /v1/messages", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusAccepted) })
	mux.HandleFunc("GET /boom", func(http.ResponseWriter, *http.Request) { panic("boom") })
	return mux
}

func serve(t *testing.T, h http.Handler, method, target string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), method, target, nil))
	return rec
}

// series is what the tests need to know about one gathered metric. Reducing
// it to plain values keeps the tests free of the protobuf model types.
type series struct {
	labels      map[string]string
	counter     float64
	sampleCount uint64
	sampleSum   float64
	buckets     int
}

// gather returns every series of the metric family called name.
func gather(t *testing.T, reg *prometheus.Registry, name string) []series {
	t.Helper()
	families, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	var out []series
	for _, f := range families {
		if f.GetName() != name {
			continue
		}
		for _, m := range f.GetMetric() {
			s := series{labels: map[string]string{}}
			for _, l := range m.GetLabel() {
				s.labels[l.GetName()] = l.GetValue()
			}
			s.counter = m.GetCounter().GetValue()
			s.sampleCount = m.GetHistogram().GetSampleCount()
			s.sampleSum = m.GetHistogram().GetSampleSum()
			s.buckets = len(m.GetHistogram().GetBucket())
			out = append(out, s)
		}
	}
	return out
}

// find returns the series of family name whose labels are exactly want.
func find(t *testing.T, reg *prometheus.Registry, name string, want map[string]string) (series, bool) {
	t.Helper()
	for _, s := range gather(t, reg, name) {
		if maps.Equal(s.labels, want) {
			return s, true
		}
	}
	return series{}, false
}

func countSeries(t *testing.T, reg *prometheus.Registry, name string) int {
	t.Helper()
	return len(gather(t, reg, name))
}

func TestRouteLabelIsThePatternThroughTheFullChain(t *testing.T) {
	// Every middleware order must give the same label set; RequestID copies
	// the request, which is exactly what hides r.Pattern from outer layers.
	orders := map[string]func(m *metrics.HTTPMetrics) []httpx.Middleware{
		"metrics outermost": func(m *metrics.HTTPMetrics) []httpx.Middleware {
			return []httpx.Middleware{m.Middleware(), httpx.RequestID()}
		},
		"metrics innermost": func(m *metrics.HTTPMetrics) []httpx.Middleware {
			return []httpx.Middleware{httpx.RequestID(), m.Middleware()}
		},
		"documented order": func(m *metrics.HTTPMetrics) []httpx.Middleware {
			return []httpx.Middleware{httpx.RequestID(), httpx.Recover(discardLogger()), httpx.AccessLog(discardLogger()), m.Middleware(), httpx.BodyLimit(1024)}
		},
	}
	for name, build := range orders {
		t.Run(name, func(t *testing.T) {
			reg := metrics.NewRegistry()
			m := metrics.NewHTTPMetrics(reg, "app")
			h := httpx.Chain(newMux(), build(m)...)

			for _, id := range []string{"1", "2", "3"} {
				serve(t, h, http.MethodGet, "/items/"+id)
			}
			serve(t, h, http.MethodPost, "/v1/messages")

			got, found := find(t, reg, "http_requests_total", map[string]string{
				"service": "app", "route": "GET /items/{id}", "method": "GET", "code": "200",
			})
			if !found || got.counter != 3 {
				t.Fatalf("GET /items/{id} counter = %+v (found %v), want 3", got, found)
			}
			if _, found := find(t, reg, "http_requests_total", map[string]string{
				"service": "app", "route": "POST /v1/messages", "method": "POST", "code": "202",
			}); !found {
				t.Error("missing series for POST /v1/messages")
			}
			if found := countSeries(t, reg, "http_requests_total"); found != 2 {
				t.Errorf("http_requests_total has %d series, want 2 (raw paths must not become labels)", found)
			}
		})
	}
}

func TestUnmatchedRequestsAreLabelledUnmatched(t *testing.T) {
	reg := metrics.NewRegistry()
	m := metrics.NewHTTPMetrics(reg, "app")
	h := httpx.Chain(newMux(), httpx.RequestID(), m.Middleware())

	for _, p := range []string{"/wp-admin", "/a/b/c", "/items"} {
		serve(t, h, http.MethodGet, p)
	}
	got, found := find(t, reg, "http_requests_total", map[string]string{
		"service": "app", "route": "unmatched", "method": "GET", "code": "404",
	})
	if !found || got.counter != 3 {
		t.Fatalf("unmatched counter = %+v (found %v), want 3", got, found)
	}
}

func TestUnknownHTTPMethodsDoNotExplodeCardinality(t *testing.T) {
	reg := metrics.NewRegistry()
	m := metrics.NewHTTPMetrics(reg, "app")
	h := httpx.Chain(newMux(), m.Middleware())
	for _, method := range []string{"BREW", "PROPFIND", "X-ATTACK-1", "X-ATTACK-2"} {
		serve(t, h, method, "/items/1")
	}
	got, found := find(t, reg, "http_requests_total", map[string]string{
		"service": "app", "route": "unmatched", "method": "OTHER", "code": "405",
	})
	if !found || got.counter != 4 {
		t.Fatalf("OTHER counter = %+v (found %v), want 4", got, found)
	}
}

func TestDurationHistogramObservesEveryRequest(t *testing.T) {
	reg := metrics.NewRegistry()
	m := metrics.NewHTTPMetrics(reg, "app")
	h := httpx.Chain(newMux(), httpx.RequestID(), m.Middleware())
	serve(t, h, http.MethodGet, "/items/1")
	serve(t, h, http.MethodGet, "/items/2")
	serve(t, h, http.MethodPost, "/v1/messages")

	hist, found := find(t, reg, "http_request_duration_seconds", map[string]string{
		"service": "app", "route": "GET /items/{id}", "method": "GET",
	})
	if !found {
		t.Fatal("histogram series missing")
	}
	if hist.sampleCount != 2 {
		t.Errorf("sample count = %d, want 2", hist.sampleCount)
	}
	if hist.sampleSum < 0 || hist.buckets == 0 {
		t.Errorf("histogram = %+v", hist)
	}
}

func TestPanickingHandlerIsCountedAs500(t *testing.T) {
	reg := metrics.NewRegistry()
	m := metrics.NewHTTPMetrics(reg, "app")
	h := httpx.Chain(newMux(), httpx.RequestID(), httpx.Recover(discardLogger()), m.Middleware())

	if rec := serve(t, h, http.MethodGet, "/boom"); rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d", rec.Code)
	}
	got, found := find(t, reg, "http_requests_total", map[string]string{
		"service": "app", "route": "GET /boom", "method": "GET", "code": "500",
	})
	if !found || got.counter != 1 {
		t.Fatalf("500 counter = %+v (found %v), want 1", got, found)
	}
}

func TestSeveralServicesCanShareOneRegistry(t *testing.T) {
	reg := metrics.NewRegistry()
	a := metrics.NewHTTPMetrics(reg, "api")
	b := metrics.NewHTTPMetrics(reg, "provider")

	serve(t, httpx.Chain(newMux(), a.Middleware()), http.MethodGet, "/items/1")
	serve(t, httpx.Chain(newMux(), b.Middleware()), http.MethodGet, "/items/1")

	for _, svc := range []string{"api", "provider"} {
		if _, found := find(t, reg, "http_requests_total", map[string]string{
			"service": svc, "route": "GET /items/{id}", "method": "GET", "code": "200",
		}); !found {
			t.Errorf("no series for service %q", svc)
		}
	}
}

func TestHandlerServesPrometheusTextExposition(t *testing.T) {
	reg := metrics.NewRegistry()
	m := metrics.NewHTTPMetrics(reg, "app")
	serve(t, httpx.Chain(newMux(), m.Middleware()), http.MethodGet, "/items/1")

	srv := httptest.NewServer(metrics.Handler(reg))
	defer srv.Close()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
		t.Errorf("Content-Type = %q, want text/plain exposition", ct)
	}
	for _, want := range []string{
		"# TYPE http_requests_total counter",
		`http_requests_total{code="200",method="GET",route="GET /items/{id}",service="app"} 1`,
		"# TYPE http_request_duration_seconds histogram",
		"go_goroutines", // the Go runtime collector is registered by NewRegistry
	} {
		if !strings.Contains(string(body), want) {
			t.Errorf("exposition lacks %q", want)
		}
	}
}
