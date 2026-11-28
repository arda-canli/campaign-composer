//go:build smoke

// Package smoke drives the running demo stack the way a browser would: only
// through nginx on the published port, with a cookie, over HTTP and
// server-sent events. It is the end-to-end proof of the whole product, from a
// brief to delivered messages with nobody messaged twice, and of the compose
// wiring around it (the seed, nginx, the trusted proxy, the internal networks).
//
// It needs the stack to be up (`make smoke` starts it) and is behind the
// "smoke" build tag, so `make test` never needs a running stack or Docker.
package smoke

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	// exampleBrief is the brief of the example itself.
	exampleBrief = "Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki kullanıcılara %30 indirim hatırlatması gönder. Samimi ama kısa olsun."

	// The limits of C1.
	smsLimit     = 160
	subjectLimit = 80

	// loginFailLimit is how many wrong passwords the api tolerates per client
	// per minute before it answers 429 (internal/auth: defaultFailLimit).
	loginFailLimit = 5

	// A healthy stack answers the live stream's first snapshot at once. If
	// nginx buffered the stream, it would arrive only when the stream ends.
	firstSnapshotBudget = 5 * time.Second
	composeBudget       = 2 * time.Minute
	// At 90 messages a second per channel the example audience (a thousand or so
	// recipients per channel) takes about fifteen seconds; five minutes is for
	// a slow machine, not a slow product.
	sendBudget = 5 * time.Minute
)

// settings are read from the environment, with the compose defaults.
type settings struct {
	base     string // BASE_URL
	username string // DEMO_USERNAME
	password string // DEMO_PASSWORD
	ready    time.Duration
}

func load(t *testing.T) settings {
	t.Helper()
	s := settings{
		base:     strings.TrimRight(env("BASE_URL", "http://localhost:3000"), "/"),
		username: env("DEMO_USERNAME", "zeynep"),
		password: env("DEMO_PASSWORD", "demo-password"),
		ready:    2 * time.Minute,
	}
	if v := os.Getenv("SMOKE_READY_TIMEOUT"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil {
			t.Fatalf("SMOKE_READY_TIMEOUT=%q: %v", v, err)
		}
		s.ready = d
	}
	if _, err := url.ParseRequestURI(s.base); err != nil {
		t.Fatalf("BASE_URL=%q is not a URL: %v", s.base, err)
	}
	return s
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// --- a step log, so a failure says where it stopped --------------------------

type timeline struct {
	t     *testing.T
	start time.Time
	rows  []string
}

// newTimeline logs a table of the steps when the test ends, failed or not.
func newTimeline(t *testing.T) *timeline {
	tl := &timeline{t: t, start: time.Now()}
	t.Cleanup(func() {
		t.Logf("steps (%s in all):\n  %s", time.Since(tl.start).Round(time.Millisecond), strings.Join(tl.rows, "\n  "))
	})
	return tl
}

// step runs fn and logs how long it took. A step that fails the test is
// recorded as the one that did not finish.
func (tl *timeline) step(name string, fn func()) {
	tl.t.Helper()
	began := time.Now()
	tl.t.Logf("-> %s", name)
	row := fmt.Sprintf("%-52s did not finish", name)
	tl.rows = append(tl.rows, row)
	i := len(tl.rows) - 1
	fn()
	took := time.Since(began).Round(time.Millisecond)
	tl.rows[i] = fmt.Sprintf("%-52s %8s", name, took)
	tl.t.Logf("ok %s (%s)", name, took)
}

// --- an HTTP client that behaves like the browser ------------------------------

type client struct {
	t      *testing.T
	base   string
	origin string // what a browser sends on a state-changing request
	http   *http.Client
}

func newClient(t *testing.T, base string) *client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	// No overall timeout: a stream lives for minutes. Each request gets a
	// context of its own instead.
	hc := &http.Client{Jar: jar, Transport: &http.Transport{}}
	t.Cleanup(hc.CloseIdleConnections)
	return &client{t: t, base: base, origin: base, http: hc}
}

func (c *client) request(ctx context.Context, method, path string, body any) *http.Request {
	c.t.Helper()
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			c.t.Fatal(err)
		}
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, reader)
	if err != nil {
		c.t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if method != http.MethodGet && method != http.MethodHead {
		// A browser names its origin on every state-changing request, and the
		// api compares it with the Host nginx forwards: sending it exercises
		// that path, which a bare client would skip.
		req.Header.Set("Origin", c.origin)
	}
	return req
}

// call performs one request and returns the whole answer.
func (c *client) call(method, path string, body any) (int, http.Header, []byte) {
	c.t.Helper()
	ctx, cancel := context.WithTimeout(c.t.Context(), 30*time.Second)
	defer cancel()
	resp, err := c.http.Do(c.request(ctx, method, path, body))
	if err != nil {
		c.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		c.t.Fatalf("%s %s: reading the answer: %v", method, path, err)
	}
	return resp.StatusCode, resp.Header, b
}

// getJSON reads one resource, which must answer 200.
func getJSON[T any](c *client, path string) T {
	c.t.Helper()
	status, _, body := c.call(http.MethodGet, path, nil)
	if status != http.StatusOK {
		c.t.Fatalf("GET %s = %d: %s", path, status, body)
	}
	return decode[T](c.t, path, body)
}

func decode[T any](t *testing.T, what string, body []byte) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(body, &v); err != nil {
		t.Fatalf("%s: not the expected JSON: %v\n%s", what, err, body)
	}
	return v
}

// --- server-sent events ----------------------------------------------------------

type frame struct {
	event, data string
	at          time.Time
}

type stream struct {
	t      *testing.T
	frames chan frame
	opened time.Time
}

// open starts a request whose answer is an event stream and reads it in the
// background until it ends or the test does.
func (c *client) open(method, path string, body any) *stream {
	c.t.Helper()
	ctx, cancel := context.WithCancel(c.t.Context())
	c.t.Cleanup(cancel)
	opened := time.Now()
	resp, err := c.http.Do(c.request(ctx, method, path, body))
	if err != nil {
		c.t.Fatalf("%s %s: %v", method, path, err)
	}
	// Closed when the test ends, which also ends the reader below.
	c.t.Cleanup(func() { _ = resp.Body.Close() })
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		c.t.Fatalf("%s %s = %d: %s", method, path, resp.StatusCode, b)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		c.t.Fatalf("%s %s answered %q, want an event stream", method, path, ct)
	}
	s := &stream{t: c.t, frames: make(chan frame, 1024), opened: opened}
	go func() {
		defer close(s.frames)
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
		var cur frame
		for sc.Scan() {
			line := sc.Text()
			switch {
			case line == "":
				if cur.event != "" || cur.data != "" {
					cur.at = time.Now()
					select {
					case s.frames <- cur:
					case <-ctx.Done():
						return
					}
				}
				cur = frame{}
			case strings.HasPrefix(line, "event:"):
				cur.event = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
			case strings.HasPrefix(line, "data:"):
				cur.data = strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			}
			// Comments (": keep-alive") and "retry:" are neither.
		}
	}()
	return s
}

// until reads frames until done accepts one, within the budget. It returns
// every frame read, the accepted one last.
func (s *stream) until(budget time.Duration, what string, done func(frame) bool) []frame {
	s.t.Helper()
	ctx, cancel := context.WithTimeout(s.t.Context(), budget)
	defer cancel()
	var got []frame
	for {
		select {
		case f, ok := <-s.frames:
			if !ok {
				s.t.Fatalf("the stream ended while waiting for %s; events so far: %v", what, names(got))
			}
			got = append(got, f)
			if done(f) {
				return got
			}
		case <-ctx.Done():
			s.t.Fatalf("gave up after %s waiting for %s; events so far: %v", budget, what, names(got))
		}
	}
}

func names(frames []frame) []string {
	out := make([]string, len(frames))
	for i, f := range frames {
		out[i] = f.event
	}
	return out
}

// --- the views of the API the test reads ------------------------------------------

type channelCounts map[string]int

func (c channelCounts) total() int {
	n := 0
	for _, v := range c {
		n += v
	}
	return n
}

// inFlight is what a finished campaign must have none of.
func (c channelCounts) inFlight() int { return c["queued"] + c["sending"] + c["accepted"] }

type campaignView struct {
	ID        string `json:"id"`
	Status    string `json:"status"`
	Version   int    `json:"version"`
	Composing bool   `json:"composing"`
	Rule      *struct {
		Conditions []json.RawMessage `json:"conditions"`
	} `json:"rule"`
	RuleDescription string   `json:"rule_description"`
	SMSBody         string   `json:"sms_body"`
	EmailSubject    string   `json:"email_subject"`
	EmailBody       string   `json:"email_body"`
	Channels        []string `json:"channels"`
	Audience        *struct {
		Total int `json:"total"`
		SMS   int `json:"sms"`
		Email int `json:"email"`
	} `json:"audience"`
	ApprovedBy    *string                  `json:"approved_by"`
	FailureReason *string                  `json:"failure_reason"`
	Counts        map[string]channelCounts `json:"counts"`
}

type snapshot struct {
	Status        string                   `json:"status"`
	Counts        map[string]channelCounts `json:"counts"`
	Totals        channelCounts            `json:"totals"`
	FailureReason string                   `json:"failure_reason"`
}

type proposal struct {
	Channels     []string       `json:"channels"`
	SMSBody      string         `json:"sms_body"`
	EmailSubject string         `json:"email_subject"`
	EmailBody    string         `json:"email_body"`
	WorstCase    map[string]int `json:"worst_case"`
	Count        struct {
		Total int `json:"total"`
	} `json:"count"`
	Version int `json:"version"`
}

type providerStats struct {
	SMS   *channelStats `json:"sms"`
	Email *channelStats `json:"email"`
}

type channelStats struct {
	Accepted            int `json:"accepted"`
	DuplicateRecipients int `json:"duplicate_recipients"`
	MaxPerRecipient     int `json:"max_per_recipient"`
	Replays             struct {
		Idempotent   int `json:"idempotent"`
		AfterAckLost int `json:"after_ack_lost"`
	} `json:"replays"`
	RateLimited struct {
		Limiter int `json:"limiter"`
		Random  int `json:"random"`
	} `json:"rate_limited"`
}

type serviceView struct {
	Name   string `json:"name"`
	Mode   string `json:"mode"`
	Status string `json:"status"`
}

type messageList struct {
	Messages []struct {
		Channel   string `json:"channel"`
		State     string `json:"state"`
		To        string `json:"to"`
		FirstName string `json:"first_name"`
	} `json:"messages"`
}

// waitReady polls until nginx serves and the api answers behind it (a 401 from
// /v1/app is the api; a 502 or 504 is nginx without one).
func waitReady(t *testing.T, s settings) {
	t.Helper()
	deadline := time.Now().Add(s.ready)
	var last string
	for {
		healthz, hErr := probe(t, s.base+"/healthz")
		app, aErr := probe(t, s.base+"/v1/app")
		if hErr == nil && aErr == nil && healthz == http.StatusOK && app == http.StatusUnauthorized {
			return
		}
		last = fmt.Sprintf("/healthz: %d %v; /v1/app: %d %v", healthz, hErr, app, aErr)
		if time.Now().After(deadline) {
			t.Fatalf("the stack at %s was not ready within %s (is it up? try `make up`); last probe: %s", s.base, s.ready, last)
		}
		select {
		case <-time.After(time.Second):
		case <-t.Context().Done():
			t.Fatal("interrupted while waiting for the stack")
		}
	}
}

func probe(t *testing.T, u string) (int, error) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return 0, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, err
	}
	_ = resp.Body.Close()
	return resp.StatusCode, nil
}

// --- the test ----------------------------------------------------------------------

// TestSmoke_BriefToDelivered is the whole product through the front door: a
// marketer signs in, writes the example brief, Claude (the demo LLM) proposes
// the audience and the copy over a stream, the marketer approves, the messages
// are sent through the queue to the mock services, their delivery reports
// complete the campaign, and the services themselves attest that nobody was
// messaged twice.
func TestSmoke_BriefToDelivered(t *testing.T) {
	s := load(t)
	tl := newTimeline(t)
	tl.step("wait for the stack to be ready", func() { waitReady(t, s) })
	c := newClient(t, s.base)

	tl.step("GET / serves the single-page app", func() {
		status, hdr, body := c.call(http.MethodGet, "/", nil)
		if status != http.StatusOK || !strings.HasPrefix(hdr.Get("Content-Type"), "text/html") || !bytes.Contains(body, []byte(`id="app"`)) {
			t.Fatalf("GET / = %d %q; want the app's index.html:\n%.300s", status, hdr.Get("Content-Type"), body)
		}
	})

	tl.step("the API and the callbacks are not open to strangers", func() {
		if status, _, body := c.call(http.MethodGet, "/v1/campaigns", nil); status != http.StatusUnauthorized {
			t.Fatalf("GET /v1/campaigns without a session = %d, want 401: %s", status, body)
		}
		// The providers call the api directly on the internal network; nginx
		// must not carry them (and must not answer them with the app's page).
		if status, _, _ := c.call(http.MethodPost, "/internal/delivery-events/sms", map[string]string{}); status != http.StatusNotFound {
			t.Fatalf("POST /internal/delivery-events/sms through nginx = %d, want 404", status)
		}
		// Metrics and readiness are internal; they must not fall through to
		// the SPA's index.html with a 200.
		for _, path := range []string{"/metrics", "/readyz"} {
			if status, _, _ := c.call(http.MethodGet, path, nil); status != http.StatusNotFound {
				t.Fatalf("GET %s through nginx = %d, want 404", path, status)
			}
		}
	})

	tl.step("GET /v1/session/demo hands the sign-in page the demo account", func() {
		status, hdr, body := c.call(http.MethodGet, "/v1/session/demo", nil)
		if status != http.StatusOK {
			t.Fatalf("GET /v1/session/demo through nginx = %d: %s (the demo stack runs with DEMO_SIGNIN_PREFILL=true)", status, body)
		}
		if got := hdr.Get("Cache-Control"); got != "no-store" {
			t.Fatalf("GET /v1/session/demo Cache-Control = %q, want no-store", got)
		}
		var demo struct {
			Username string `json:"username"`
		}
		if err := json.Unmarshal(body, &demo); err != nil || demo.Username != s.username {
			t.Fatalf("GET /v1/session/demo = %s (%v), want username %q", body, err, s.username)
		}
	})

	tl.step("POST /v1/session signs in", func() {
		status, _, body := c.call(http.MethodPost, "/v1/session", map[string]string{"username": s.username, "password": s.password})
		if status != http.StatusOK {
			t.Fatalf("sign in = %d: %s (the demo credentials come from DEMO_USERNAME and DEMO_PASSWORD)", status, body)
		}
		u, _ := url.Parse(s.base)
		if len(c.http.Jar.Cookies(u)) == 0 {
			t.Fatal("sign in set no session cookie")
		}
	})

	tl.step("GET /v1/app reports the demo with the mock LLM", func() {
		app := getJSON[struct {
			Environment string `json:"environment"`
			LLM         struct {
				Mode string `json:"mode"`
			} `json:"llm"`
		}](c, "/v1/app")
		if app.LLM.Mode != "demo" || app.Environment != "demo" {
			t.Fatalf("GET /v1/app = %+v, want environment demo and llm.mode demo: the smoke test must never reach a real model", app)
		}
	})

	var id string
	tl.step("POST /v1/campaigns creates a draft", func() {
		status, _, body := c.call(http.MethodPost, "/v1/campaigns", map[string]string{"brief": exampleBrief})
		if status != http.StatusCreated {
			t.Fatalf("create campaign = %d: %s", status, body)
		}
		created := decode[campaignView](t, "create campaign", body)
		if created.Status != "draft" || created.ID == "" {
			t.Fatalf("a new campaign = %+v, want a draft with an id", created)
		}
		id = created.ID
	})

	var prop proposal
	tl.step("compose: the brief becomes an audience and streamed copy", func() {
		run := c.open(http.MethodPost, "/v1/campaigns/"+id+"/compose", map[string]string{"brief": exampleBrief})
		var first time.Duration
		frames := run.until(composeBudget, "the end of the compose run", func(f frame) bool {
			if first == 0 {
				first = f.at.Sub(run.opened)
			}
			return f.event == "done"
		})
		last := frames[len(frames)-1]
		t.Logf("   %d events %v; first after %s, last after %s", len(frames), names(frames), first.Round(time.Millisecond), last.at.Sub(run.opened).Round(time.Millisecond))

		for _, f := range frames {
			if f.event == "error" {
				t.Fatalf("the compose run reported an error: %s", f.data)
			}
		}
		if frames[0].event != "run" {
			t.Fatalf("the first event is %q, want run", frames[0].event)
		}
		if !slices.Contains(names(frames), "draft") {
			t.Fatalf("no draft event: the copy was not streamed; events %v", names(frames))
		}
		done := decode[struct {
			End string `json:"end"`
		}](t, "done event", []byte(last.data))
		if done.End != "proposed" {
			t.Fatalf("the run ended %q, want proposed; events %v", done.End, names(frames))
		}
		i := slices.IndexFunc(frames, func(f frame) bool { return f.event == "proposal" })
		if i < 0 {
			t.Fatalf("no proposal before done; events %v", names(frames))
		}
		prop = decode[proposal](t, "proposal event", []byte(frames[i].data))

		if !slices.Contains(prop.Channels, "sms") || !slices.Contains(prop.Channels, "email") {
			t.Fatalf("the proposal covers channels %v, want sms and email", prop.Channels)
		}
		if prop.SMSBody == "" || prop.EmailSubject == "" || prop.EmailBody == "" {
			t.Fatalf("the proposal lacks copy: sms %q, subject %q, body %d bytes", prop.SMSBody, prop.EmailSubject, len(prop.EmailBody))
		}
		// C1, as computed by the backend for the recipient with the longest first name.
		if w := prop.WorstCase["sms_body"]; w < 1 || w > smsLimit {
			t.Fatalf("SMS worst case = %d characters, want 1..%d", w, smsLimit)
		}
		if w := prop.WorstCase["email_subject"]; w < 1 || w > subjectLimit {
			t.Fatalf("subject worst case = %d characters, want 1..%d", w, subjectLimit)
		}
		if prop.Count.Total < 1 {
			t.Fatalf("the proposal's audience is %d, want customers", prop.Count.Total)
		}
	})

	var draft campaignView
	tl.step("GET the campaign: a saved draft with an audience", func() {
		draft = getJSON[campaignView](c, "/v1/campaigns/"+id)
		if draft.Status != "draft" || draft.Composing || draft.Rule == nil || len(draft.Rule.Conditions) < 1 {
			t.Fatalf("draft = %+v, want a finished draft with a rule", draft)
		}
		if draft.SMSBody == "" || draft.EmailSubject == "" || draft.EmailBody == "" {
			t.Fatalf("the draft is missing copy: %+v", draft)
		}
		if draft.Audience == nil || draft.Audience.Total < 1 || draft.Audience.SMS < 1 || draft.Audience.Email < 1 {
			t.Fatalf("audience = %+v, want customers reachable on both channels (is the crm seeded?)", draft.Audience)
		}
		if draft.Version != prop.Version {
			t.Fatalf("draft version %d, the proposal said %d", draft.Version, prop.Version)
		}
		t.Logf("   rule: %s", draft.RuleDescription)
		t.Logf("   audience: %d customers, %d by SMS, %d by email", draft.Audience.Total, draft.Audience.SMS, draft.Audience.Email)
	})

	// Open the live stream before approving: its first snapshot is sent at
	// once, so how soon it arrives tells whether nginx is passing the stream
	// through or holding it back.
	var live *stream
	tl.step("GET .../live: the first snapshot is not held back by nginx", func() {
		live = c.open(http.MethodGet, "/v1/campaigns/"+id+"/live", nil)
		frames := live.until(firstSnapshotBudget, "the first status snapshot", func(f frame) bool { return f.event == "status" })
		got := decode[snapshot](t, "status event", []byte(frames[len(frames)-1].data))
		if got.Status != "draft" {
			t.Fatalf("the first snapshot says %q, want draft", got.Status)
		}
		t.Logf("   first snapshot after %s", frames[len(frames)-1].at.Sub(live.opened).Round(time.Millisecond))
	})

	var approvedAt time.Time
	tl.step("POST .../approve starts the send", func() {
		status, _, body := c.call(http.MethodPost, "/v1/campaigns/"+id+"/approve", map[string]int{"version": draft.Version})
		if status != http.StatusAccepted {
			t.Fatalf("approve = %d: %s, want 202", status, body)
		}
		approved := decode[campaignView](t, "approve", body)
		if approved.Status != "approving" || approved.ApprovedBy == nil || *approved.ApprovedBy == "" {
			t.Fatalf("approved campaign = %+v, want approving with an approver", approved)
		}
		approvedAt = time.Now()
	})

	tl.step("follow .../live until the campaign completes", func() {
		var last snapshot
		var seen []string
		nextLog := time.Now()
		live.until(sendBudget, "the campaign to complete", func(f frame) bool {
			if f.event != "status" {
				return false
			}
			last = decode[snapshot](t, "status event", []byte(f.data))
			if len(seen) == 0 || seen[len(seen)-1] != last.Status {
				seen = append(seen, last.Status)
			}
			if time.Now().After(nextLog) {
				t.Logf("   %5s  %-9s sms %v email %v", time.Since(approvedAt).Round(time.Second), last.Status, last.Counts["sms"], last.Counts["email"])
				nextLog = time.Now().Add(3 * time.Second)
			}
			return last.Status == "completed" || last.Status == "failed"
		})
		if last.Status != "completed" {
			t.Fatalf("the campaign ended %q (%s), want completed; statuses seen %v", last.Status, last.FailureReason, seen)
		}
		t.Logf("   completed %s after approval; statuses seen %v", time.Since(approvedAt).Round(time.Millisecond), seen)
	})

	var final campaignView
	tl.step("every message is accounted for", func() {
		final = getJSON[campaignView](c, "/v1/campaigns/"+id)
		if final.Status != "completed" || final.FailureReason != nil {
			t.Fatalf("final campaign = %+v, want completed with no failure", final)
		}
		want := map[string]int{"sms": final.Audience.SMS, "email": final.Audience.Email}
		for _, ch := range []string{"sms", "email"} {
			n := final.Counts[ch]
			if n.inFlight() != 0 {
				t.Errorf("%s: %d messages still queued, sending or accepted: %v", ch, n.inFlight(), n)
			}
			// Delivered, undelivered, failed and skipped add up to everyone
			// the campaign was to reach on this channel (A2 and S2 together:
			// nobody lost, nobody counted twice).
			if terminal := n["delivered"] + n["undelivered"] + n["failed"] + n["skipped"]; terminal != want[ch] || n.total() != want[ch] {
				t.Errorf("%s: delivered+undelivered+failed+skipped = %d (all states %d), want the audience's %d: %v", ch, terminal, n.total(), want[ch], n)
			}
			if n["delivered"] == 0 {
				t.Errorf("%s: nothing was delivered: %v", ch, n)
			}
			t.Logf("   %-5s %v", ch, n)
		}
	})

	tl.step("the providers report no duplicate recipient", func() {
		stats := getJSON[providerStats](c, "/v1/campaigns/"+id+"/provider-stats")
		for name, ch := range map[string]*channelStats{"sms": stats.SMS, "email": stats.Email} {
			if ch == nil {
				t.Errorf("%s: the provider could not be asked, want its numbers", name)
				continue
			}
			counts := final.Counts[name]
			if ch.DuplicateRecipients != 0 || ch.MaxPerRecipient > 1 {
				t.Errorf("%s: %d duplicate recipients, up to %d messages to one recipient; want 0 and 1", name, ch.DuplicateRecipients, ch.MaxPerRecipient)
			}
			// What the provider accepted is what the app says it handed over
			// and the provider's own reports closed.
			if ch.Accepted < counts["delivered"]+counts["undelivered"] {
				t.Errorf("%s: the provider accepted %d, but the app counts %d delivered and %d undelivered", name, ch.Accepted, counts["delivered"], counts["undelivered"])
			}
			t.Logf("   %-5s accepted %d, duplicates %d, replays (idempotent %d, after a lost ack %d), 429s (limiter %d, random %d)",
				name, ch.Accepted, ch.DuplicateRecipients, ch.Replays.Idempotent, ch.Replays.AfterAckLost, ch.RateLimited.Limiter, ch.RateLimited.Random)
		}
	})

	tl.step("messages carry masked addresses only", func() {
		digits := regexp.MustCompile(`\d{8,}`)
		maskedEmail := regexp.MustCompile(`^.\*\*\*@.+$`) // one letter, then ***
		for _, ch := range []string{"sms", "email"} {
			list := getJSON[messageList](c, "/v1/campaigns/"+id+"/messages?limit=5&channel="+ch)
			if len(list.Messages) == 0 {
				t.Fatalf("%s: no messages listed", ch)
			}
			for _, m := range list.Messages {
				masked := strings.Contains(m.To, "*")
				if ch == "sms" {
					masked = masked && !digits.MatchString(m.To)
				} else {
					masked = maskedEmail.MatchString(m.To)
				}
				if !masked || m.Channel != ch {
					t.Errorf("%s message to %q (channel %q): want a masked address", ch, m.To, m.Channel)
				}
			}
			t.Logf("   %-5s e.g. %q to %s", ch, list.Messages[0].To, list.Messages[0].FirstName)
		}
	})

	tl.step("GET /v1/system: every service is up", func() {
		sys := getJSON[struct {
			Services []serviceView `json:"services"`
		}](c, "/v1/system")
		var got []string
		for _, svc := range sys.Services {
			got = append(got, svc.Name+" "+svc.Mode+" "+svc.Status)
			if svc.Status != "up" {
				t.Errorf("%s is %s", svc.Name, svc.Status)
			}
		}
		for _, want := range []string{"crm", "sms-service", "email-service"} {
			if !slices.ContainsFunc(sys.Services, func(svc serviceView) bool { return svc.Name == want }) {
				t.Errorf("/v1/system does not list %s: %v", want, got)
			}
		}
		t.Logf("   %s", strings.Join(got, "; "))
	})
}

// TestSmoke_LoginThrottleCountsEachClient proves the sign-in throttle sees the
// real client behind nginx and not nginx itself (D-019).
//
// The api never logs addresses, so the key cannot be read from its log; it is
// shown by behaviour instead. One client (a request made from inside the web
// container, which nginx sees as 127.0.0.1) guesses wrong passwords until it is
// refused with 429, even when it then gives the right one. A second client (this
// test, which nginx sees as the Docker host's address) must be unaffected: if
// the api keyed on its peer, which is nginx's address for both, they would
// share one budget and the second would be locked out too.
func TestSmoke_LoginThrottleCountsEachClient(t *testing.T) {
	s := load(t)
	tl := newTimeline(t)
	tl.step("wait for the stack to be ready", func() { waitReady(t, s) })
	web := webContainer(t)

	attempt := func(password string) int {
		t.Helper()
		return execLogin(t, web, s.username, password)
	}

	tl.step("one client guesses until it is refused", func() {
		var got []int
		for i := 1; i <= loginFailLimit+1; i++ {
			code := attempt(fmt.Sprintf("wrong-%d", i))
			got = append(got, code)
			if code == http.StatusTooManyRequests {
				break
			}
			if code != http.StatusUnauthorized {
				t.Fatalf("guess %d: status %d, want 401 or 429; so far %v", i, code, got)
			}
		}
		if got[len(got)-1] != http.StatusTooManyRequests {
			t.Fatalf("answers %v, want a 429 by guess %d", got, loginFailLimit+1)
		}
		// A budget left over from a run in the last minute makes the 429 come
		// earlier; on a fresh one it is exactly the sixth.
		t.Logf("   answers %v", got)
	})

	tl.step("it stays locked out even with the right password", func() {
		if code := attempt(s.password); code != http.StatusTooManyRequests {
			t.Fatalf("the right password from a throttled client = %d, want 429", code)
		}
	})

	tl.step("another client is not affected", func() {
		c := newClient(t, s.base)
		status, _, body := c.call(http.MethodPost, "/v1/session", map[string]string{"username": s.username, "password": s.password})
		if status != http.StatusOK {
			t.Fatalf("a second client's sign-in = %d: %s; the throttle is counting both clients as one (TRUSTED_PROXIES or X-Real-IP is wrong)", status, body)
		}
	})
}

// webContainer is the running web container of the compose project. The
// throttle test borrows its network position: from inside it a request reaches
// nginx as 127.0.0.1, a different client from the host. The test is skipped
// when Docker cannot be reached, e.g. when BASE_URL points at another machine.
func webContainer(t *testing.T) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "docker", "ps", "-q",
		"--filter", "label=com.docker.compose.project=campaign-composer",
		"--filter", "label=com.docker.compose.service=web").Output()
	id := strings.TrimSpace(string(out))
	if err != nil || id == "" || strings.Contains(id, "\n") {
		t.Skipf("SKIPPED, not passed: needs exactly one running web container of the campaign-composer compose project (docker ps: %q, %v)", id, err)
	}
	return id
}

var statusLine = regexp.MustCompile(`HTTP/1\.[01] (\d{3})`)

// execLogin posts a sign-in from inside the web container with busybox wget and
// returns the status nginx relayed from the api. wget -S prints the status
// line, and exits non-zero on a 4xx, which is not an error here.
func execLogin(t *testing.T, container, username, password string) int {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	body, err := json.Marshal(map[string]string{"username": username, "password": password})
	if err != nil {
		t.Fatal(err)
	}
	out, _ := exec.CommandContext(ctx, "docker", "exec", container,
		"wget", "-S", "-O", "/dev/null", "--header", "Content-Type: application/json", "--post-data", string(body),
		"http://127.0.0.1/v1/session").CombinedOutput()
	m := statusLine.FindAllSubmatch(out, -1)
	if len(m) == 0 {
		t.Fatalf("no HTTP status in wget's output (the web image's busybox may differ):\n%s", out)
	}
	var code int
	if _, err := fmt.Sscanf(string(m[len(m)-1][1]), "%d", &code); err != nil {
		t.Fatal(err)
	}
	return code
}
