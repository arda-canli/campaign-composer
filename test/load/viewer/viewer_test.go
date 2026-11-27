package viewer

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func parseAll(t *testing.T, in string) []Frame {
	t.Helper()
	var got []Frame
	if err := Parse(strings.NewReader(in), func(f Frame) bool { got = append(got, f); return true }); err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return got
}

func TestParse(t *testing.T) {
	in := "retry: 2000\n\n" +
		": keep-alive\n\n" +
		"event: status\ndata: {\"a\":1}\n\n" +
		"event: status\r\ndata: {\"a\":2}\r\n\r\n" +
		"data: one\ndata: two\n\n" +
		"event: tail\ndata: unfinished" // no blank line: never dispatched
	got := parseAll(t, in)
	want := []Frame{
		{Retry: 2 * time.Second},
		{Event: "status", Data: `{"a":1}`},
		{Event: "status", Data: `{"a":2}`},
		{Data: "one\ntwo"},
	}
	if len(got) != len(want) {
		t.Fatalf("frames = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("frame %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestParse_AFrameSplitAcrossReads(t *testing.T) {
	// The network may cut anywhere; the parser must not depend on where.
	pr := &oneByte{s: "event: status\ndata: {\"x\":1}\n\n"}
	var got []Frame
	if err := Parse(pr, func(f Frame) bool { got = append(got, f); return true }); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Data != `{"x":1}` {
		t.Errorf("frames = %+v", got)
	}
}

type oneByte struct {
	s string
	i int
}

func (o *oneByte) Read(p []byte) (int, error) {
	if o.i >= len(o.s) {
		return 0, fmt.Errorf("eof: %w", errEOF)
	}
	p[0] = o.s[o.i]
	o.i++
	return 1, nil
}

func TestParse_StopsWhenToldTo(t *testing.T) {
	n := 0
	err := Parse(strings.NewReader("data: 1\n\ndata: 2\n\ndata: 3\n\n"), func(Frame) bool { n++; return n < 2 })
	if err != nil || n != 2 {
		t.Errorf("calls = %d, err = %v; want 2, nil", n, err)
	}
}

// snapshot writes one status event whose "at" is the given time.
func snapshot(w http.ResponseWriter, status string, at time.Time) {
	fmt.Fprintf(w, "event: status\ndata: {\"status\":%q,\"at\":%q}\n\n", status, at.Format(time.RFC3339Nano))
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
}

func fastConfig(url string, now func() time.Time) Config {
	return Config{URL: url, Cookie: "session=abc", Now: now, Backoff: time.Millisecond}
}

func TestRun_ReadsUntilTheFinalSnapshotAndMeasuresLatency(t *testing.T) {
	t0 := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
	var gotCookie string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotCookie = r.Header.Get("Cookie")
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "retry: 2000\n\n")
		snapshot(w, "sending", t0)
		snapshot(w, "sending", t0.Add(time.Second))
		snapshot(w, "completed", t0.Add(2*time.Second))
	}))
	defer srv.Close()

	// The client's clock reads 40 ms after each snapshot's "at".
	var calls, firsts atomic.Int32
	now := func() time.Time { return t0.Add(time.Duration(calls.Add(1)-1)*time.Second + 40*time.Millisecond) }
	cfg := fastConfig(srv.URL, now)
	cfg.OnFirstSnapshot = func() { firsts.Add(1) }
	res := Run(t.Context(), cfg)
	if firsts.Load() != 1 {
		t.Errorf("OnFirstSnapshot called %d times, want once", firsts.Load())
	}

	if !res.GotFinal || res.FinalStatus != "completed" {
		t.Fatalf("GotFinal = %v, FinalStatus = %q; want true, completed", res.GotFinal, res.FinalStatus)
	}
	if res.Snapshots != 3 || res.Connects != 1 {
		t.Errorf("Snapshots = %d, Connects = %d; want 3, 1", res.Snapshots, res.Connects)
	}
	if len(res.LatenciesMS) != 3 {
		t.Fatalf("latencies = %v, want one per snapshot", res.LatenciesMS)
	}
	for _, l := range res.LatenciesMS {
		if l < 39.9 || l > 40.1 {
			t.Errorf("latency = %v ms, want 40", l)
		}
	}
	if gotCookie != "session=abc" {
		t.Errorf("Cookie header = %q, want the session cookie", gotCookie)
	}
}

func TestRun_CountsRefusalsAndKeepsTrying(t *testing.T) {
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch n.Add(1) {
		case 1, 2:
			w.Header().Set("Retry-After", "0")
			http.Error(w, "full", http.StatusServiceUnavailable)
		case 3:
			http.Error(w, "bad gateway", http.StatusBadGateway)
		default:
			w.Header().Set("Content-Type", "text/event-stream")
			snapshot(w, "completed", time.Now())
		}
	}))
	defer srv.Close()
	res := Run(t.Context(), fastConfig(srv.URL, time.Now))
	if !res.GotFinal {
		t.Fatal("the viewer gave up before the stream opened")
	}
	if res.Refusals["http_503"] != 2 || res.Refusals["http_502"] != 1 || res.Connects != 4 {
		t.Errorf("Refusals = %v, Connects = %d; want 2x http_503, 1x http_502, 4 connects", res.Refusals, res.Connects)
	}
}

func TestRun_ReconnectsAfterTheStreamBreaksAndRecordsTheBreak(t *testing.T) {
	t0 := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		if n.Add(1) == 1 {
			snapshot(w, "sending", t0)
			return // the handler ends: the stream is cut before any final snapshot
		}
		snapshot(w, "sending", t0.Add(time.Minute))
		snapshot(w, "completed", t0.Add(2*time.Minute))
	}))
	defer srv.Close()

	res := Run(t.Context(), fastConfig(srv.URL, time.Now))
	if !res.GotFinal || res.Connects != 2 {
		t.Fatalf("GotFinal = %v, Connects = %d; want true, 2", res.GotFinal, res.Connects)
	}
	if len(res.Breaks) != 1 {
		t.Fatalf("Breaks = %+v, want one", res.Breaks)
	}
	b := res.Breaks[0]
	if b.Cause != "eof" || b.ReconnectedAt.Before(b.At) || !b.FirstSnapshotAt.Equal(t0.Add(time.Minute)) {
		t.Errorf("break = %+v; want cause eof, reconnect after the break, first snapshot at %v", b, t0.Add(time.Minute))
	}
}

func TestRun_StopsWhenTheContextEnds(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		snapshot(w, "sending", time.Now())
		<-r.Context().Done() // never ends on its own
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 150*time.Millisecond)
	defer cancel()
	res := Run(ctx, fastConfig(srv.URL, time.Now))
	if res.GotFinal || res.Snapshots != 1 {
		t.Errorf("GotFinal = %v, Snapshots = %d; want false, 1", res.GotFinal, res.Snapshots)
	}
}

func TestRun_AFailedCampaignIsAlsoFinal(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		snapshot(w, "failed", time.Now())
	}))
	defer srv.Close()
	res := Run(t.Context(), fastConfig(srv.URL, time.Now))
	if !res.GotFinal || res.FinalStatus != "failed" {
		t.Errorf("GotFinal = %v, FinalStatus = %q; want the failed snapshot to end the viewer", res.GotFinal, res.FinalStatus)
	}
}
