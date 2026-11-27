package live_test

import (
	"bufio"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/live"
	"github.com/arda-canli/campaign-composer/internal/platform/httpx"
)

// item is one block of an event stream: an event with its data, a comment, or
// the retry instruction.
type item struct {
	event, data, comment, retry string
}

// stream is a client reading an event stream.
type stream struct {
	header http.Header
	body   io.ReadCloser
	items  chan item
}

// serve starts the handler on a real HTTP server whose connection timeouts
// are the given ones, as the production server's are (httpx.DefaultServerConfig).
func serve(t *testing.T, e *env, timeout time.Duration) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.Handle(live.RoutePattern, e.Hub.Handler())
	srv := httptest.NewUnstartedServer(mux)
	srv.Config.WriteTimeout = timeout
	srv.Config.ReadTimeout = timeout
	srv.Start()
	t.Cleanup(srv.Close) // after the clients are gone: see open
	return srv
}

// request starts a GET of a campaign's live stream. The body is closed when
// the test ends, before the server is: Server.Close waits for open requests,
// and a stream is open until its client leaves.
func request(t *testing.T, srv *httptest.Server, id string) (status int, header http.Header, body io.ReadCloser) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL+"/v1/campaigns/"+id+"/live", http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatalf("GET live: %v", err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	return resp.StatusCode, resp.Header, resp.Body
}

// reply is a response that is not a stream, read in full.
type reply struct {
	status int
	header http.Header
	body   []byte
}

// get requests a campaign's live stream and reads whatever comes back, which
// must be a finite answer (an error), not the stream.
func get(t *testing.T, srv *httptest.Server, id string) reply {
	t.Helper()
	status, header, rest := request(t, srv, id)
	body, err := io.ReadAll(rest)
	if err != nil {
		t.Fatalf("reading the answer: %v", err)
	}
	return reply{status: status, header: header, body: body}
}

// open connects to the stream of a campaign and reads it in the background.
func open(t *testing.T, srv *httptest.Server, id uuid.UUID) *stream {
	t.Helper()
	status, header, body := request(t, srv, id.String())
	if status != http.StatusOK {
		answer, _ := io.ReadAll(body)
		t.Fatalf("GET live = %d: %s", status, answer)
	}
	s := &stream{header: header, body: body, items: make(chan item, 64)}
	go func() {
		defer close(s.items)
		sc := bufio.NewScanner(body)
		var cur item
		for sc.Scan() {
			line := sc.Text()
			switch {
			case line == "":
				if cur != (item{}) {
					s.items <- cur
				}
				cur = item{}
			case strings.HasPrefix(line, ":"):
				cur.comment = strings.TrimSpace(line[1:])
			case strings.HasPrefix(line, "event:"):
				cur.event = strings.TrimSpace(line[len("event:"):])
			case strings.HasPrefix(line, "data:"):
				cur.data = strings.TrimSpace(line[len("data:"):])
			case strings.HasPrefix(line, "retry:"):
				cur.retry = strings.TrimSpace(line[len("retry:"):])
			}
		}
	}()
	return s
}

// next returns the next block, or fails if the stream ends or stalls.
func (s *stream) next(t testing.TB) item {
	t.Helper()
	ctx := deadline(t)
	select {
	case it, ok := <-s.items:
		if !ok {
			t.Fatal("the stream ended while an event was expected")
		}
		return it
	case <-ctx.Done():
		t.Fatal("no event arrived on the stream")
		return item{}
	}
}

// snapshot reads the next block, which must be a status event.
func (s *stream) snapshot(t testing.TB) live.Snapshot {
	t.Helper()
	it := s.next(t)
	if it.event != "status" {
		t.Fatalf("event = %+v, want a status event", it)
	}
	var snap live.Snapshot
	if err := json.Unmarshal([]byte(it.data), &snap); err != nil {
		t.Fatalf("data %q is not a snapshot: %v", it.data, err)
	}
	return snap
}

// ended waits for the server to end the stream.
func (s *stream) ended(t testing.TB) {
	t.Helper()
	ctx := deadline(t)
	for {
		select {
		case _, ok := <-s.items:
			if !ok {
				return
			}
		case <-ctx.Done():
			t.Fatal("the stream did not end")
		}
	}
}

// elapse lets real time pass. A write deadline is an absolute moment on the
// real clock, which no fake clock moves, so the only way to get past one is to
// wait for it. It is the one real wait in these tests.
func elapse(t testing.TB, d time.Duration) {
	t.Helper()
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-t.Context().Done():
	}
}

func problemOf(t testing.TB, r reply) httpx.Problem {
	t.Helper()
	if got := r.header.Get("Content-Type"); got != "application/problem+json" {
		t.Errorf("Content-Type = %q, want application/problem+json", got)
	}
	var p httpx.Problem
	if err := json.Unmarshal(r.body, &p); err != nil {
		t.Fatalf("the body is not a problem document: %v\n%s", err, r.body)
	}
	if p.Status != r.status {
		t.Errorf("problem status = %d, want it to match the response's %d", p.Status, r.status)
	}
	return p
}

// Row 7: the stream is well formed, and it outlives the server's WriteTimeout.
func TestSSE_StreamsSnapshotsPastTheServersWriteTimeout(t *testing.T) {
	leakCheck(t)
	e := newEnv(t)
	c := e.campaignWith(1, sms, sms)
	e.start()
	e.listening()
	const writeTimeout = 100 * time.Millisecond
	srv := serve(t, e, writeTimeout)

	s := open(t, srv, c.ID)

	h := s.header
	for name, want := range map[string]string{
		"Content-Type":      "text/event-stream",
		"Cache-Control":     "no-store",
		"X-Accel-Buffering": "no",
	} {
		if got := h.Get(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	if first := s.next(t); first.retry != "2000" {
		t.Errorf("first block = %+v, want the retry instruction retry: 2000", first)
	}
	initial := s.snapshot(t)
	if initial.CampaignID != c.ID || count(initial, sms, domain.StateQueued) != 2 {
		t.Errorf("initial snapshot = %+v, want campaign %s with 2 queued sms", initial, c.ID)
	}

	// Everything from here on is written after the server's own deadline (100
	// ms after the request) has passed. Without the handler extending it, the
	// next write would fail and the stream would end.
	elapse(t, 3*writeTimeout)
	for round := uint(1); round <= 2; round++ {
		e.move(c.ID, round, sms, domain.StateAccepted)
		e.notify(c.ID)
		e.waitMetric("live_notifications_total", map[string]string{"watched": "true"}, float64(round))
		e.Tick.settle(t)
		if got := count(s.snapshot(t), sms, domain.StateAccepted); got != int(round) {
			t.Fatalf("round %d: accepted = %d", round, got)
		}
	}

	e.Tick.fire(t, keepAlive)
	if it := s.next(t); it.comment == "" || it.event != "" {
		t.Errorf("block on the keep-alive tick = %+v, want a comment line", it)
	}
}

// Row 8: what goes wrong before the stream starts is a problem document.
func TestSSE_ErrorsBeforeTheStreamAreProblemDocuments(t *testing.T) {
	leakCheck(t)
	e := newEnv(t, func(o *live.Options) { o.MaxSubscribers = 1 })
	c := e.campaignWith(1, sms)
	e.start()
	e.listening()
	srv := serve(t, e, 5*time.Second)

	t.Run("an id that is not a UUID", func(t *testing.T) {
		resp := get(t, srv, "not-a-uuid")
		if resp.status != http.StatusNotFound {
			t.Fatalf("status = %d, want 404", resp.status)
		}
		if p := problemOf(t, resp); p.Code != "not_found" {
			t.Errorf("code = %q, want not_found", p.Code)
		}
	})

	t.Run("an unknown campaign", func(t *testing.T) {
		resp := get(t, srv, uuid.NewString())
		if resp.status != http.StatusNotFound {
			t.Fatalf("status = %d, want 404", resp.status)
		}
		if p := problemOf(t, resp); p.Code != "not_found" {
			t.Errorf("code = %q, want not_found", p.Code)
		}
	})

	t.Run("the first read fails", func(t *testing.T) {
		e.Reads.failNext(1)
		resp := get(t, srv, c.ID.String())
		if resp.status != http.StatusServiceUnavailable {
			t.Fatalf("status = %d, want 503", resp.status)
		}
		if p := problemOf(t, resp); p.Code != "unavailable" {
			t.Errorf("code = %q, want unavailable", p.Code)
		}
		// The cause is for the log: it can name hosts and statements.
		if strings.Contains(string(resp.body), "counts unavailable") {
			t.Errorf("the answer leaks the error: %s", resp.body)
		}
	})

	t.Run("over the subscriber limit", func(t *testing.T) {
		// The failures above must not have kept the one slot.
		s := open(t, srv, c.ID)
		s.next(t) // retry
		s.snapshot(t)

		resp := get(t, srv, c.ID.String())
		if resp.status != http.StatusServiceUnavailable {
			t.Fatalf("status = %d, want 503", resp.status)
		}
		p := problemOf(t, resp)
		if p.Code != "too_many_streams" {
			t.Errorf("code = %q, want too_many_streams", p.Code)
		}
		if resp.header.Get("Retry-After") == "" {
			t.Error("a 503 should say when to come back: Retry-After is missing")
		}
	})
}

// Row 9: leaving, closing and shutting down end the stream and free everything.
func TestSSE_ADisconnectedClientIsRemoved(t *testing.T) {
	leakCheck(t)
	e := newEnv(t)
	c := e.campaignWith(1, sms)
	e.start()
	e.listening()
	srv := serve(t, e, 5*time.Second)
	s := open(t, srv, c.ID)
	s.next(t)
	s.snapshot(t)
	e.waitGauge("live_subscribers", 1)
	e.waitGauge("live_campaigns_watched", 1)

	if err := s.body.Close(); err != nil {
		t.Fatal(err)
	}

	e.waitGauge("live_subscribers", 0)
	e.waitGauge("live_campaigns_watched", 0)
}

func TestSSE_CloseEndsEveryOpenStream(t *testing.T) {
	leakCheck(t)
	e := newEnv(t)
	c := e.campaignWith(1, sms)
	e.start()
	e.listening()
	srv := serve(t, e, 5*time.Second)
	a, b := open(t, srv, c.ID), open(t, srv, c.ID)
	for _, s := range []*stream{a, b} {
		s.next(t)
		s.snapshot(t)
	}

	e.Hub.Close()

	a.ended(t)
	b.ended(t)
	if resp := get(t, srv, c.ID.String()); resp.status != http.StatusServiceUnavailable {
		t.Errorf("GET after Close = %d, want 503", resp.status)
	}
	e.waitGauge("live_subscribers", 0)
}

func TestSSE_StreamsEndWhenRunsContextEnds(t *testing.T) {
	leakCheck(t)
	e := newEnv(t)
	c := e.campaignWith(1, sms)
	cancel := e.start()
	e.listening()
	srv := serve(t, e, 5*time.Second)
	s := open(t, srv, c.ID)
	s.next(t)
	s.snapshot(t)

	cancel()

	s.ended(t)
}
