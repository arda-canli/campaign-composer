package runner_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus"
	"go.uber.org/goleak"

	"github.com/arda-canli/campaign-composer/internal/auth"
	"github.com/arda-canli/campaign-composer/internal/campaign/campaigntest"
	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/composer"
	"github.com/arda-canli/campaign-composer/internal/composer/llm"
	"github.com/arda-canli/campaign-composer/internal/composer/proposal"
	"github.com/arda-canli/campaign-composer/internal/composer/runner"
	"github.com/arda-canli/campaign-composer/internal/crmclient"
	"github.com/arda-canli/campaign-composer/internal/platform/config"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

const (
	exampleBrief = "Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki kullanıcılara %30 indirim hatırlatması gönder. Samimi ama kısa olsun."

	// briefRuleJSON is the example brief's rule, the way a strict tool schema
	// makes Claude write it.
	briefRuleJSON = `{"conditions":[` +
		`{"type":"attribute","field":"city","op":"in","values":["İstanbul"]},` +
		`{"type":"event","event":"cart_add","op":"occurred_within_days","days":30,"min_count":1},` +
		`{"type":"event","event":"purchase","op":"not_occurred_within_days","days":30,"min_count":1}]}`

	username    = "elif"
	displayName = "Elif K."
	password    = "demo-password-1"
	secret      = "secret-a-0123456789-0123456789-aaaa"

	// waitFor bounds every wait for something the runner does on its own. A
	// healthy run takes milliseconds.
	waitFor = 15 * time.Second

	leaseFor   = 45 * time.Second
	renewEvery = 10 * time.Second // distinct from the keep-alive, so a test can tell the fake tickers apart
	keepAlive  = 20 * time.Second
)

var cities = []string{"Ankara", "Antalya", "Bursa", "İstanbul", "İzmir"}

func catalog() segment.Catalog { return segment.DefaultCatalog(cities) }

// forbiddenInLogs is what must never reach a log line: the marketer's words,
// the copy and customers' names. Every env checks its logs against it.
var forbiddenInLogs = []string{
	"sepetine ürün ekleyip", "Sepet hatırlatma", "sepetin seni bekliyor", "bıraktığın ürünlerde",
	"Zeynep", "Gülşahnur", "Kadıköy", "Sadece Avrupa yakası", "Daha kısa yap", "Hangi yaka",
}

// leakCheck fails the test if it leaves goroutines behind. It is registered
// first so that it runs after every other cleanup: the server, the runner and
// the pool are all gone by then.
func leakCheck(t *testing.T) {
	t.Helper()
	before := goleak.IgnoreCurrent()
	t.Cleanup(func() { goleak.VerifyNone(t, before) })
}

func deadline(t testing.TB) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), waitFor)
	t.Cleanup(cancel)
	return ctx
}

// syncBuffer is a log sink that is safe to read while the server writes.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// --- the CRM and the model ------------------------------------------------

// fakeCRM stands in for the CRM service.
type fakeCRM struct{ languages []crmclient.LanguageCount }

func (f fakeCRM) Count(_ context.Context, r segment.Rule) (crmclient.Count, error) {
	return crmclient.Count{
		// Both is above the bound sms + email - total (1016): the audience
		// holds people with no consent, so the overlap is counted, not derived.
		Rule: r, Description: segment.Describe(r, catalog()), Total: 1284, SMS: 1100, Email: 1200, Both: 1050,
		MaxFirstNameLen: crmclient.ChannelInts{SMS: 9, Email: 9},
		NonGSMNames:     &crmclient.ChannelInts{SMS: 120, Email: 340},
		Languages:       f.languages,
	}, nil
}

func (fakeCRM) Sample(context.Context, segment.Rule, int, string) ([]crmclient.Customer, error) {
	return []crmclient.Customer{{
		ID: uuid.MustParse("11111111-1111-4111-8111-111111111111"), FirstName: "Zeynep", LastInitial: "K",
		City: "İstanbul", District: "Kadıköy", EmailConsent: true,
	}}, nil
}

func (fakeCRM) FindCustomers(context.Context, string, int) ([]crmclient.Customer, error) {
	return nil, nil
}

// gate is an llm.LLM in front of another one that can hold its calls: it
// tells the test that a call began, and lets a held call through only when
// the test says so, or ends it when the call's context ends. A run in flight
// is something a test can wait for without sleeping.
type gate struct {
	inner   llm.LLM
	entered chan struct{}

	mu      sync.Mutex
	holds   int           // how many of the next calls are held
	release chan struct{} // closed by open
}

func newGate(inner llm.LLM) *gate { return &gate{inner: inner, entered: make(chan struct{}, 64)} }

// hold makes the next n calls wait; later ones pass through.
func (g *gate) hold(n int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.holds += n
	if g.release == nil {
		g.release = make(chan struct{})
	}
}

// open lets every held call through.
func (g *gate) open() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.release != nil {
		close(g.release)
		g.release, g.holds = nil, 0
	}
}

func (g *gate) Turn(ctx context.Context, req llm.TurnRequest, onDelta func(llm.Delta)) (llm.Turn, error) {
	g.mu.Lock()
	var release chan struct{}
	if g.holds > 0 {
		g.holds--
		release = g.release
	}
	g.mu.Unlock()
	g.entered <- struct{}{}
	if release != nil {
		select {
		case <-release:
		case <-ctx.Done():
			return llm.Turn{}, ctx.Err()
		}
	}
	return g.inner.Turn(ctx, req, onDelta)
}

// waitEntered blocks until n more model calls have begun.
func (g *gate) waitEntered(t testing.TB, n int) {
	t.Helper()
	ctx := deadline(t)
	for range n {
		select {
		case <-g.entered:
		case <-ctx.Done():
			t.Fatal("the run never reached the model")
		}
	}
}

// --- scripted turns ---------------------------------------------------------

func validProposal() proposal.Input {
	rule, err := segment.DecodeRule([]byte(briefRuleJSON))
	if err != nil {
		panic(err)
	}
	return proposal.Input{
		Name: "Sepet hatırlatma %30",
		Rule: rule,
		AudienceSummary: "Son 30 günde sepete ürün ekleyip alışveriş yapmayan İstanbul'daki müşteriler; " +
			"SMS ve e-posta, yalnızca izin verenler.",
		Channels:     []string{"sms", "email"},
		Language:     "tr",
		SMSBody:      "Selam {{first_name}}, sepetin seni bekliyor! %30 indirim, kaçırma.",
		EmailSubject: "{{first_name}}, sepetindeki ürünler seni bekliyor",
		EmailBody:    "Merhaba {{first_name}},\n\nSepetinde bıraktığın ürünlerde bugün %30 indirim var.",
	}
}

func proposeCall(id string, mods ...func(*proposal.Input)) llm.Call {
	in := validProposal()
	for _, m := range mods {
		m(&in)
	}
	b, err := json.Marshal(in)
	if err != nil {
		panic(err)
	}
	return llm.Call{ID: id, Name: "propose_campaign", Input: string(b)}
}

func countCall(id string) llm.Call {
	return llm.Call{ID: id, Name: "count_audience", Input: `{"rule":` + briefRuleJSON + `}`}
}

func askCall(id, question string) llm.Call {
	b, _ := json.Marshal(map[string]string{"question": question})
	return llm.Call{ID: id, Name: "ask_marketer", Input: string(b)}
}

func tools(calls ...llm.Call) llm.Turn { return llm.ToolUseTurn(calls...) }

// oddly rewrites the thinking block of a turn's raw content the way no
// re-encoder would write it: keys in another order, odd whitespace, a
// signature with characters JSON may escape, and a trailing newline. A run
// layer that decoded and re-encoded the content would change every byte of
// it.
func oddly(t llm.Turn) llm.Turn {
	const head = `[{"type":"thinking","thinking":"","signature":"`
	raw := string(t.Raw)
	i := strings.Index(raw, `"},`)
	if !strings.HasPrefix(raw, head) || i < 0 {
		panic("unexpected raw content: " + raw)
	}
	t.Raw = json.RawMessage("[ {\"signature\" : \"EqQBCkYIBxgC/+Zx\\u002b==\",\n\t\"type\":\"thinking\" ,  \"thinking\": \"\"} ," + raw[i+3:])
	t.Raw = json.RawMessage(strings.TrimSuffix(string(t.Raw), "]") + " \n]\n")
	return t
}

// withUsage sets a turn's token usage.
func withUsage(t llm.Turn, in, out, cacheRead, cacheWrite int) llm.Turn {
	return llm.WithUsage(t, llm.Usage{InputTokens: in, OutputTokens: out, CacheReadTokens: cacheRead, CacheWriteTokens: cacheWrite})
}

// --- fake tickers -----------------------------------------------------------

// tickers are the injected Options.Ticker. Every ticker the runner makes gets
// its own channel; fire sends one tick to every live ticker of a period.
type tickers struct {
	mu    sync.Mutex
	live  map[time.Duration][]chan time.Time
	count map[time.Duration]int
}

func (k *tickers) New(d time.Duration) (<-chan time.Time, func()) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.live == nil {
		k.live, k.count = map[time.Duration][]chan time.Time{}, map[time.Duration]int{}
	}
	ch := make(chan time.Time)
	k.live[d] = append(k.live[d], ch)
	k.count[d]++
	return ch, func() {
		k.mu.Lock()
		defer k.mu.Unlock()
		k.live[d] = slices.DeleteFunc(k.live[d], func(c chan time.Time) bool { return c == ch })
	}
}

// fire waits until n tickers of period d are live, then delivers one tick to
// each. The channels are unbuffered, so a send completes when the runner has
// taken the tick.
func (k *tickers) fire(t testing.TB, d time.Duration, n int) {
	t.Helper()
	ctx := deadline(t)
	var chans []chan time.Time
	for {
		k.mu.Lock()
		chans = slices.Clone(k.live[d])
		k.mu.Unlock()
		if len(chans) >= n {
			break
		}
		if ctx.Err() != nil {
			t.Fatalf("only %d of %d tickers of %v were ever made", len(chans), n, d)
		}
		runtime.Gosched()
	}
	for _, ch := range chans {
		select {
		case ch <- time.Time{}:
		case <-ctx.Done():
			t.Fatalf("a ticker of %v never took its tick", d)
		}
	}
}

// --- the environment --------------------------------------------------------

type envOptions struct {
	runner        func(*runner.Options)
	serverTimeout time.Duration
	withoutAuth   bool
	wrapStore     func(runner.Store) runner.Store
	llm           func(llm.LLM) llm.LLM
	engineBudgets composer.Budgets
	// languages is the language split the fake CRM reports; nil is unknown.
	languages []crmclient.LanguageCount
}

// env is one runner on a real HTTP server, in front of a migrated database,
// the real store, a real engine over a scripted model, and a fake CRM.
type env struct {
	t *testing.T
	campaigntest.Env
	Script *llm.Script
	Gate   *gate
	Engine *composer.Engine
	Runner *runner.Runner
	Srv    *httptest.Server
	Client *http.Client
	Logs   *syncBuffer
	Reg    *prometheus.Registry
	Tick   *tickers

	ids    atomic.Uint64
	closed chan struct{} // one value per server-side connection that closed
}

// newEnv builds the whole stack over the given scripted turns. Every env
// checks, when its test ends, that nothing private reached the logs.
func newEnv(t *testing.T, steps []llm.Step, mods ...func(*envOptions)) *env {
	t.Helper()
	leakCheck(t)
	var eo envOptions
	for _, m := range mods {
		m(&eo)
	}
	base := campaigntest.NewEnv(t)
	e := &env{
		t: t, Env: base, Script: llm.NewScript(steps...), Logs: &syncBuffer{}, Reg: prometheus.NewRegistry(),
		Tick: &tickers{}, closed: make(chan struct{}, 64),
	}
	e.Gate = newGate(e.Script)
	var model llm.LLM = e.Gate
	if eo.llm != nil {
		model = eo.llm(e.Gate)
	}
	log := slog.New(slog.NewJSONHandler(e.Logs, &slog.HandlerOptions{Level: slog.LevelDebug}))

	eng, err := composer.NewEngine(composer.Options{
		LLM: model, CRM: fakeCRM{languages: eo.languages}, Catalog: catalog(), Model: "claude-test-1", Clock: base.Clock,
		Budgets: eo.engineBudgets, Log: log, Registerer: e.Reg,
	})
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	e.Engine = eng

	var st runner.Store = base.Store
	if eo.wrapStore != nil {
		st = eo.wrapStore(st)
	}
	ro := runner.Options{
		Engine: eng, Store: st, Clock: base.Clock, Model: "claude-test-1",
		NewID: func() uuid.UUID { return campaigntest.SeqID(uint(5000 + e.ids.Add(1))) },
		Lease: leaseFor, RenewEvery: renewEvery, KeepAlive: keepAlive,
		Location:      time.FixedZone("Europe/Istanbul", 3*3600),
		CustomerCount: func(context.Context) (int, error) { return 5000, nil },
		Ticker:        e.Tick.New, Log: log, Registerer: e.Reg,
	}
	if eo.runner != nil {
		eo.runner(&ro)
	}
	r, err := runner.New(ro)
	if err != nil {
		t.Fatalf("runner.New: %v", err)
	}
	e.Runner = r

	mux := http.NewServeMux()
	if eo.withoutAuth {
		mux.Handle(runner.RoutePattern, r.Handler())
		mux.Handle(runner.CancelRoutePattern, r.CancelHandler())
	} else {
		a, err := auth.New(auth.Options{
			Username: username, Password: config.Secret(password), DisplayName: displayName, Secret: config.Secret(secret),
		})
		if err != nil {
			t.Fatalf("auth.New: %v", err)
		}
		a.Routes(mux)
		mux.Handle(runner.RoutePattern, a.Require(r.Handler()))
		mux.Handle(runner.CancelRoutePattern, a.Require(r.CancelHandler()))
	}
	e.Srv = httptest.NewUnstartedServer(mux)
	if eo.serverTimeout > 0 {
		e.Srv.Config.WriteTimeout, e.Srv.Config.ReadTimeout = eo.serverTimeout, eo.serverTimeout
	}
	e.Srv.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		if s == http.StateClosed {
			e.closed <- struct{}{}
		}
	}
	e.Srv.Start()
	t.Cleanup(e.Srv.Close)
	t.Cleanup(func() {
		// Every run is over before the server, and then the database, go.
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if err := r.Close(ctx); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	t.Cleanup(func() {
		logs := e.Logs.String()
		for _, s := range forbiddenInLogs {
			if strings.Contains(logs, s) {
				t.Errorf("the logs carry private text %q:\n%s", s, logs)
			}
		}
	})

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	e.Client = &http.Client{Jar: jar}
	if !eo.withoutAuth {
		e.login()
	}
	return e
}

func (e *env) login() {
	e.t.Helper()
	body := fmt.Sprintf(`{"username":%q,"password":%q}`, username, password)
	req, err := http.NewRequestWithContext(e.t.Context(), http.MethodPost, e.Srv.URL+"/v1/session", strings.NewReader(body))
	if err != nil {
		e.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := e.Client.Do(req)
	if err != nil {
		e.t.Fatalf("login: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		e.t.Fatalf("login = %d", resp.StatusCode)
	}
}

// draft creates campaign n as a draft with the example brief.
func (e *env) draft(n uint) domain.Campaign {
	e.t.Helper()
	c := domain.Campaign{ID: campaigntest.SeqID(n), Name: "Yeni kampanya", Brief: exampleBrief}
	if err := e.Store.CreateCampaign(e.t.Context(), c); err != nil {
		e.t.Fatalf("CreateCampaign: %v", err)
	}
	got, err := e.Store.GetCampaign(e.t.Context(), c.ID)
	if err != nil {
		e.t.Fatal(err)
	}
	return got
}

// runID is the id the runner's nth run gets.
func runID(n uint) uuid.UUID { return campaigntest.SeqID(5000 + n) }

// --- HTTP -------------------------------------------------------------------

// reply is a response that is not a stream, read in full.
type reply struct {
	status int
	header http.Header
	body   []byte
}

// request starts a compose request. The body is closed when the test ends,
// before the server is: Server.Close waits for open requests, and a stream is
// open until its client leaves.
func (e *env) request(ctx context.Context, id string, body string) (status int, header http.Header, rc io.ReadCloser) {
	e.t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.Srv.URL+"/v1/campaigns/"+id+"/compose", strings.NewReader(body))
	if err != nil {
		e.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := e.Client.Do(req)
	if err != nil {
		e.t.Fatalf("POST compose: %v", err)
	}
	e.t.Cleanup(func() { _ = resp.Body.Close() })
	return resp.StatusCode, resp.Header, resp.Body
}

// post sends a compose request and reads whatever comes back, which must be a
// finite answer (an error), not the stream.
func (e *env) post(id, body string) reply {
	e.t.Helper()
	status, header, rc := e.request(e.t.Context(), id, body)
	b, err := io.ReadAll(rc)
	if err != nil {
		e.t.Fatalf("reading the answer: %v", err)
	}
	return reply{status: status, header: header, body: b}
}

func (r reply) problem(t testing.TB) (code string) {
	t.Helper()
	if got := r.header.Get("Content-Type"); got != "application/problem+json" {
		t.Errorf("Content-Type = %q, want application/problem+json (body %s)", got, r.body)
	}
	var p struct {
		Status int    `json:"status"`
		Code   string `json:"code"`
	}
	if err := json.Unmarshal(r.body, &p); err != nil {
		t.Fatalf("the body is not a problem document: %v\n%s", err, r.body)
	}
	if p.Status != r.status {
		t.Errorf("problem status = %d, want it to match the response's %d", p.Status, r.status)
	}
	return p.Code
}

// frame is one block of an event stream.
type frame struct{ event, data, comment string }

// stream is a client reading an event stream.
type stream struct {
	header http.Header
	frames chan frame
}

// open starts a compose run and reads its stream in the background.
func (e *env) open(id uuid.UUID, body string) *stream {
	e.t.Helper()
	return e.openCtx(e.t.Context(), id, body)
}

func (e *env) openCtx(ctx context.Context, id uuid.UUID, body string) *stream {
	e.t.Helper()
	status, header, rc := e.request(ctx, id.String(), body)
	if status != http.StatusOK {
		b, _ := io.ReadAll(rc)
		e.t.Fatalf("POST compose = %d: %s", status, b)
	}
	s := &stream{header: header, frames: make(chan frame, 256)}
	go func() {
		defer close(s.frames)
		sc := bufio.NewScanner(rc)
		sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
		var cur frame
		for sc.Scan() {
			line := sc.Text()
			switch {
			case line == "":
				if cur != (frame{}) {
					s.frames <- cur
				}
				cur = frame{}
			case strings.HasPrefix(line, ":"):
				cur.comment = strings.TrimSpace(line[1:])
			case strings.HasPrefix(line, "event:"):
				cur.event = strings.TrimSpace(line[len("event:"):])
			case strings.HasPrefix(line, "data:"):
				cur.data = strings.TrimSpace(line[len("data:"):])
			}
		}
	}()
	return s
}

// next returns the next block, or fails if the stream ends or stalls.
func (s *stream) next(t testing.TB) frame {
	t.Helper()
	ctx := deadline(t)
	select {
	case f, ok := <-s.frames:
		if !ok {
			t.Fatal("the stream ended while an event was expected")
		}
		return f
	case <-ctx.Done():
		t.Fatal("no event arrived on the stream")
		return frame{}
	}
}

// all reads the stream to its end.
func (s *stream) all(t testing.TB) []frame {
	t.Helper()
	ctx := deadline(t)
	var out []frame
	for {
		select {
		case f, ok := <-s.frames:
			if !ok {
				return out
			}
			out = append(out, f)
		case <-ctx.Done():
			t.Fatalf("the stream did not end; got %v", keys(out))
		}
	}
}

// keys flattens frames to their event names ("comment" for a keep-alive).
func keys(frames []frame) []string {
	out := make([]string, len(frames))
	for i, f := range frames {
		out[i] = f.event
		if f.event == "" && f.comment != "" {
			out[i] = "comment"
		}
	}
	return out
}

// withoutDrafts drops the draft frames, whose number depends on chunking.
func withoutDrafts(keys []string) []string {
	return slices.DeleteFunc(slices.Clone(keys), func(k string) bool { return k == "draft" })
}

// eventData decodes the data of the first frame of an event.
func eventData(t testing.TB, frames []frame, event string) map[string]any {
	t.Helper()
	for _, f := range frames {
		if f.event == event {
			var m map[string]any
			if err := json.Unmarshal([]byte(f.data), &m); err != nil {
				t.Fatalf("data of %s is not a JSON object: %v\n%s", event, err, f.data)
			}
			return m
		}
	}
	t.Fatalf("no %s event among %v", event, keys(frames))
	return nil
}

// --- the database -------------------------------------------------------------

type leaseState struct {
	RunID *uuid.UUID
	Until *time.Time
	Runs  int
}

func (e *env) lease(id uuid.UUID) leaseState {
	e.t.Helper()
	var s leaseState
	err := e.Pool.QueryRow(e.t.Context(), `SELECT compose_run_id, compose_lease_until, compose_runs FROM campaigns WHERE id = $1`, id).
		Scan(&s.RunID, &s.Until, &s.Runs)
	if err != nil {
		e.t.Fatalf("read the lease: %v", err)
	}
	return s
}

type runRow struct {
	ID                             uuid.UUID
	Kind, End, UserName            string
	Failure                        *string
	Turns, Repairs                 int
	In, Out, CacheRead, CacheWrite int
	Started, Finished              time.Time
}

func (e *env) runs(id uuid.UUID) []runRow {
	e.t.Helper()
	rows, err := e.Pool.Query(e.t.Context(), `SELECT id, kind, end_state, user_name, failure_code, turns, repairs, input_tokens, output_tokens,
		cache_read_tokens, cache_write_tokens, started_at, finished_at FROM composer_runs WHERE campaign_id = $1 ORDER BY started_at, id`, id)
	if err != nil {
		e.t.Fatal(err)
	}
	defer rows.Close()
	var out []runRow
	for rows.Next() {
		var r runRow
		if err := rows.Scan(&r.ID, &r.Kind, &r.End, &r.UserName, &r.Failure, &r.Turns, &r.Repairs, &r.In, &r.Out, &r.CacheRead, &r.CacheWrite, &r.Started, &r.Finished); err != nil {
			e.t.Fatal(err)
		}
		r.Started, r.Finished = r.Started.UTC(), r.Finished.UTC()
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		e.t.Fatal(err)
	}
	return out
}

func (e *env) turnCount(id uuid.UUID) int {
	e.t.Helper()
	var n int
	if err := e.Pool.QueryRow(e.t.Context(), `SELECT count(*) FROM composer_turns WHERE campaign_id = $1`, id).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

func (e *env) campaign(id uuid.UUID) domain.Campaign {
	e.t.Helper()
	c, err := e.Store.GetCampaign(e.t.Context(), id)
	if err != nil {
		e.t.Fatal(err)
	}
	return c
}

// checkInvariants runs llm.CheckInvariants over every request the model
// received, which is the whole conversation when the runs continue one.
func (e *env) checkInvariants() {
	e.t.Helper()
	if err := llm.CheckInvariants(e.Script.Requests()); err != nil {
		e.t.Errorf("the requests break the provider's invariants:\n%v", err)
	}
}

// metric reads a metric of the shared registry.
func (e *env) metric(name string, labels map[string]string) float64 {
	e.t.Helper()
	return campaigntest.Metric(e.t, e.Reg, name, labels)
}

// waitMetric blocks, yielding the processor, until the metric reaches at least
// want. There is no sleep: the run is already going on in another goroutine.
func (e *env) waitMetric(name string, labels map[string]string, want float64) {
	e.t.Helper()
	ctx := deadline(e.t)
	for e.metric(name, labels) < want {
		if ctx.Err() != nil {
			e.t.Fatalf("%s%v never reached %v (is %v)", name, labels, want, e.metric(name, labels))
		}
		runtime.Gosched()
	}
}

// settled waits until no run is in flight any more. It is called after the
// stream of a run has ended, and the slot is the last thing a run lets go of.
func (e *env) settled() {
	e.t.Helper()
	ctx := deadline(e.t)
	for e.metric("composer_runner_active", nil) != 0 {
		if ctx.Err() != nil {
			e.t.Fatal("the run never finished")
		}
		runtime.Gosched()
	}
}
