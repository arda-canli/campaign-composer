// Package viewer is a live-status client for the load harness: it reads a
// campaign's server-sent-event stream the way the browser's EventSource does
// (reconnecting after the delay the server asks for) and records what a
// dashboard viewer would experience: refusals, breaks, and how long a snapshot
// took from the server reading it to this client receiving it.
//
// It lives apart from the harness's main package, without a build tag, so that
// the container-side binary of the 990-viewer run can share it and so that its
// parsing is covered by `make test`.
package viewer

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

var errEOF = io.EOF

// Frame is one server-sent event. A block that carries only a retry field
// (the hub's first line) is delivered with Retry set and nothing else.
type Frame struct {
	Event, Data string
	Retry       time.Duration
}

// Parse reads frames from r and calls fn as each one ends (at its blank line),
// until fn returns false or r ends. A frame cut off by the end of r is not
// delivered. It does not depend on where the network splits the bytes.
func Parse(r io.Reader, fn func(Frame) bool) error {
	br := bufio.NewReader(r)
	var cur Frame
	var data []string
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return fmt.Errorf("read stream: %w", err)
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			cur.Data = strings.Join(data, "\n")
			if cur.Event != "" || cur.Data != "" || cur.Retry != 0 {
				if !fn(cur) {
					return nil
				}
			}
			cur, data = Frame{}, nil
			continue
		}
		if strings.HasPrefix(line, ":") {
			continue // a comment, such as the keep-alive
		}
		field, value, _ := strings.Cut(line, ":")
		value = strings.TrimPrefix(value, " ")
		switch field {
		case "event":
			cur.Event = value
		case "data":
			data = append(data, value)
		case "retry":
			if ms, err := strconv.Atoi(value); err == nil && ms > 0 {
				cur.Retry = time.Duration(ms) * time.Millisecond
			}
		}
	}
}

// Config is one viewer.
type Config struct {
	// URL is the campaign's live stream; Cookie is the "name=value" session
	// cookie sent with it.
	URL, Cookie string
	// Client carries the requests. Share one across viewers; nil means a
	// default client with no overall timeout (a stream lives for minutes).
	Client *http.Client
	// Now reads the clock the latency is measured against, which must be the
	// clock the server stamps "at" with; nil means time.Now.
	Now func() time.Time
	// Backoff is the pause before reconnecting. Zero means what the server
	// asked for in its retry field, or two seconds before it has said.
	Backoff time.Duration
	// OnFirstSnapshot, when set, is called once, when the first snapshot
	// arrives: the viewer is then established.
	OnFirstSnapshot func()
}

// Break is one time the stream went away before the final snapshot.
type Break struct {
	At            time.Time // when the client noticed
	Cause         string    // eof, read_error
	ReconnectedAt time.Time // zero until a connection opened again
	// FirstSnapshotAt is the server's "at" of the first snapshot after the
	// reconnect: it proves the stream is served by a process that is up again.
	FirstSnapshotAt time.Time
}

// Result is what one viewer saw.
type Result struct {
	Connects    int            // connection attempts, including refused ones
	Refusals    map[string]int // why attempts failed: http_503, conn_refused, ...
	Snapshots   int
	LatenciesMS []float64 // per snapshot: client receipt minus the server's "at"
	GotFinal    bool
	FinalStatus string
	Breaks      []Break
}

type snap struct {
	Status string    `json:"status"`
	At     time.Time `json:"at"`
}

func final(status string) bool { return status == "completed" || status == "failed" }

// Run follows the stream until the campaign is completed or failed, or ctx
// ends. A refused or broken connection is retried, which is what a browser
// does, and counted.
func Run(ctx context.Context, cfg Config) Result {
	if cfg.Client == nil {
		cfg.Client = &http.Client{}
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	res := Result{Refusals: map[string]int{}}
	retry := 2 * time.Second // EventSource's default until the server says
	pause := func(d time.Duration) bool {
		if cfg.Backoff > 0 {
			d = cfg.Backoff
		}
		select {
		case <-time.After(d):
			return true
		case <-ctx.Done():
			return false
		}
	}
	open := -1 // index in res.Breaks of the break not yet resolved

	for ctx.Err() == nil {
		res.Connects++
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, cfg.URL, nil)
		if err != nil {
			res.Refusals["bad_request"]++
			return res
		}
		req.Header.Set("Cookie", cfg.Cookie)
		req.Header.Set("Accept", "text/event-stream")
		resp, err := cfg.Client.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return res
			}
			res.Refusals[classify(err)]++
			if !pause(retry) {
				return res
			}
			continue
		}
		if resp.StatusCode != http.StatusOK {
			res.Refusals["http_"+strconv.Itoa(resp.StatusCode)]++
			wait := retry
			if s, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && s > 0 {
				wait = time.Duration(s) * time.Second
			}
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
			_ = resp.Body.Close()
			if !pause(wait) {
				return res
			}
			continue
		}
		if open >= 0 {
			res.Breaks[open].ReconnectedAt = cfg.Now()
		}

		parseErr := Parse(resp.Body, func(f Frame) bool {
			if f.Retry > 0 {
				retry = f.Retry
			}
			if f.Event != "status" {
				return true
			}
			var s snap
			if json.Unmarshal([]byte(f.Data), &s) != nil {
				res.Refusals["bad_snapshot"]++
				return true
			}
			received := cfg.Now()
			res.Snapshots++
			if res.Snapshots == 1 && cfg.OnFirstSnapshot != nil {
				cfg.OnFirstSnapshot()
			}
			res.LatenciesMS = append(res.LatenciesMS, float64(received.Sub(s.At))/float64(time.Millisecond))
			if open >= 0 && res.Breaks[open].FirstSnapshotAt.IsZero() {
				res.Breaks[open].FirstSnapshotAt = s.At
				open = -1
			}
			if final(s.Status) {
				res.GotFinal, res.FinalStatus = true, s.Status
				return false
			}
			return true
		})
		_ = resp.Body.Close()
		if res.GotFinal || ctx.Err() != nil {
			return res
		}
		cause := "eof"
		if parseErr != nil {
			cause = "read_error"
		}
		res.Breaks = append(res.Breaks, Break{At: cfg.Now(), Cause: cause})
		open = len(res.Breaks) - 1
		if !pause(retry) {
			return res
		}
	}
	return res
}

// classify names why a request got no response.
func classify(err error) string {
	s := err.Error()
	switch {
	case strings.Contains(s, "connection refused"):
		return "conn_refused"
	case strings.Contains(s, "reset by peer"):
		return "conn_reset"
	case strings.Contains(s, "timeout") || strings.Contains(s, "deadline"):
		return "timeout"
	case strings.Contains(s, "EOF"):
		return "eof"
	}
	return "conn_error"
}
