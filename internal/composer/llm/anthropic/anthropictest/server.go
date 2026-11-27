// Package anthropictest is a fake Anthropic API for tests: an httptest server
// that records every request (headers and body) and answers with the replies
// a test queued, server-sent-event streams and JSON errors. No test of the
// Anthropic client, and no test of anything built on it, needs a key or a
// network (AI2).
//
// The server can deliver a stream in small chunks, cut the connection after
// part of it, or hang, so that the client's decoder is tried where a real
// network is hostile: inside a multi-byte character, inside an event, between
// two events.
package anthropictest

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

// Request is one request the server received.
type Request struct {
	Method string
	Path   string
	Query  string
	Header http.Header
	// Body is the request body exactly as it came over the wire.
	Body []byte
}

// Ending is what the server does after it wrote a reply's body.
type Ending int

// The ways a reply can end.
const (
	// EndClean finishes the response normally.
	EndClean Ending = iota
	// EndCut closes the connection abruptly, as a dropped network does: the
	// client sees a body that stops without its terminating chunk.
	EndCut
	// EndHang leaves the response open until the request's context ends,
	// which is how a client that gives up, or times out, is exercised.
	EndHang
)

// Reply is one canned response.
type Reply struct {
	// Status is the HTTP status; 200 when zero.
	Status int
	// Header is added to the response. A missing request-id is filled in.
	Header http.Header
	Body   []byte
	// Chunk, when positive, writes the body that many bytes at a time and
	// flushes after each piece, so the client reads the stream in odd pieces.
	Chunk int
	// End says what happens after the body.
	End Ending
}

// SSE is a 200 reply that streams events.
func SSE(events []byte) Reply {
	return Reply{Status: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: events}
}

// JSONError is an error reply in the API's envelope. It asks the client to
// retry at once (Retry-After-Ms: 0), so a retry test never waits in real time.
func JSONError(status int, errType, message string) Reply {
	return Reply{
		Status: status,
		Header: http.Header{"Content-Type": {"application/json"}, "Retry-After-Ms": {"0"}},
		Body:   fmt.Appendf(nil, `{"type":"error","error":{"type":%q,"message":%q}}`, errType, message),
	}
}

// Chunked returns r delivered n bytes at a time.
func (r Reply) Chunked(n int) Reply { r.Chunk = n; return r }

// Cut returns r ending with the connection dropped.
func (r Reply) Cut() Reply { r.End = EndCut; return r }

// Hang returns r ending with the response left open.
func (r Reply) Hang() Reply { r.End = EndHang; return r }

// With returns r with one more response header.
func (r Reply) With(key, value string) Reply {
	h := http.Header{}
	for k, v := range r.Header {
		h[k] = append([]string(nil), v...)
	}
	h.Set(key, value)
	r.Header = h
	return r
}

// Server is a running fake. Replies are used in the order they were queued,
// one per request; a request that finds the queue empty fails the test.
type Server struct {
	// URL is the base URL to give the client.
	URL string

	t  testing.TB
	mu sync.Mutex
	// queue is what is left to answer; reqs is what was received.
	queue []Reply
	reqs  []Request
}

// Start runs a server and stops it when the test ends.
func Start(t testing.TB) *Server {
	t.Helper()
	s := &Server{t: t}
	srv := httptest.NewServer(http.HandlerFunc(s.handle))
	t.Cleanup(srv.Close)
	s.URL = srv.URL
	return s
}

// Enqueue adds replies, one per request to come.
func (s *Server) Enqueue(replies ...Reply) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.queue = append(s.queue, replies...)
}

// Requests returns a copy of every request received so far, in order.
func (s *Server) Requests() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Request, len(s.reqs))
	for i, r := range s.reqs {
		r.Header = r.Header.Clone()
		r.Body = append([]byte(nil), r.Body...)
		out[i] = r
	}
	return out
}

// Pending is how many queued replies have not been used.
func (s *Server) Pending() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.queue)
}

func (s *Server) handle(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		s.t.Errorf("anthropictest: reading a request body: %v", err)
	}

	s.mu.Lock()
	s.reqs = append(s.reqs, Request{Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery, Header: r.Header.Clone(), Body: body})
	n := len(s.reqs)
	var rep Reply
	queued := len(s.queue) > 0
	if queued {
		rep, s.queue = s.queue[0], s.queue[1:]
	}
	s.mu.Unlock()

	if !queued {
		s.t.Errorf("anthropictest: request %d arrived with no reply queued", n)
		// Told not to retry, so a missing reply is one failure and not three.
		w.Header().Set("X-Should-Retry", "false")
		http.Error(w, "no reply queued", http.StatusInternalServerError)
		return
	}
	s.write(w, r, n, rep)
}

func (s *Server) write(w http.ResponseWriter, r *http.Request, n int, rep Reply) {
	for k, v := range rep.Header {
		w.Header()[k] = v
	}
	if w.Header().Get("Request-Id") == "" {
		w.Header().Set("Request-Id", fmt.Sprintf("req_test_%04d", n))
	}
	status := rep.Status
	if status == 0 {
		status = http.StatusOK
	}
	w.WriteHeader(status)

	flusher, _ := w.(http.Flusher)
	body := rep.Body
	for len(body) > 0 {
		piece := body
		if rep.Chunk > 0 && len(piece) > rep.Chunk {
			piece = piece[:rep.Chunk]
		}
		if _, err := w.Write(piece); err != nil {
			return
		}
		if flusher != nil {
			flusher.Flush()
		}
		body = body[len(piece):]
	}

	switch rep.End {
	case EndClean:
	case EndCut:
		hj, ok := w.(http.Hijacker)
		if !ok {
			s.t.Errorf("anthropictest: the response writer cannot be hijacked, so the connection cannot be cut")
			return
		}
		conn, _, err := hj.Hijack()
		if err != nil {
			s.t.Errorf("anthropictest: hijack: %v", err)
			return
		}
		_ = conn.Close()
	case EndHang:
		<-r.Context().Done()
	}
}
