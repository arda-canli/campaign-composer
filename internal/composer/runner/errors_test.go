package runner_test

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/arda-canli/campaign-composer/internal/composer/llm"
	"github.com/arda-canli/campaign-composer/internal/composer/runner"
)

// postRaw sends body with the given content type to a path and reads the answer.
func (e *env) postRaw(path, contentType, body string) reply {
	e.t.Helper()
	req, err := http.NewRequestWithContext(e.t.Context(), http.MethodPost, e.Srv.URL+path, strings.NewReader(body))
	if err != nil {
		e.t.Fatal(err)
	}
	req.Header.Set("Content-Type", contentType)
	resp, err := e.Client.Do(req)
	if err != nil {
		e.t.Fatalf("POST %s: %v", path, err)
	}
	e.t.Cleanup(func() { _ = resp.Body.Close() })
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		e.t.Fatal(err)
	}
	return reply{status: resp.StatusCode, header: resp.Header, body: b}
}

// Row 7: everything that can go wrong before the stream starts is a problem
// document, and none of it keeps the lease or reaches the model.
func TestCompose_ErrorsBeforeTheStreamAreProblemDocuments(t *testing.T) {
	e := newEnv(t, []llm.Step{llm.Reply(tools(proposeCall("toolu_1")))})
	fresh := e.draft(1)
	withConversation := e.draft(2)
	e.open(withConversation.ID, `{"brief":`+jsonString(exampleBrief)+`}`).all(t)
	runsBefore := e.lease(withConversation.ID).Runs
	pathOf := func(id string) string { return "/v1/campaigns/" + id + "/compose" }

	const json = "application/json"
	tests := []struct {
		name, path, contentType, body string
		status                        int
		code                          string
		campaign                      uuid.UUID // whose lease must be free afterwards, with its runs unchanged
	}{
		{"malformed JSON", pathOf(fresh.ID.String()), json, `{"brief":`, 400, "invalid_request", fresh.ID},
		{"not JSON", pathOf(fresh.ID.String()), "text/plain", `{"brief":"x"}`, 415, "invalid_request", fresh.ID},
		{"no field", pathOf(fresh.ID.String()), json, `{}`, 400, "invalid_request", fresh.ID},
		{"two fields", pathOf(fresh.ID.String()), json, `{"brief":"a","message":"b"}`, 400, "invalid_request", fresh.ID},
		{"all three", pathOf(fresh.ID.String()), json, `{"brief":"a","message":"b","answer":"c"}`, 400, "invalid_request", fresh.ID},
		{"empty text", pathOf(fresh.ID.String()), json, `{"brief":""}`, 400, "invalid_request", fresh.ID},
		{"blank text", pathOf(fresh.ID.String()), json, `{"brief":"  \n\t "}`, 400, "invalid_request", fresh.ID},
		{"1001 characters", pathOf(fresh.ID.String()), json, `{"brief":"` + strings.Repeat("ş", 1001) + `"}`, 400, "invalid_request", fresh.ID},
		{"unknown field", pathOf(fresh.ID.String()), json, `{"brief":"x","extra":1}`, 400, "invalid_request", fresh.ID},
		{"not a string", pathOf(fresh.ID.String()), json, `{"brief":5}`, 400, "invalid_request", fresh.ID},
		{"null", pathOf(fresh.ID.String()), json, `{"brief":null}`, 400, "invalid_request", fresh.ID},
		{"a body that is too large", pathOf(fresh.ID.String()), json, `{"brief":"` + strings.Repeat("a", 100<<10) + `"}`, 413, "invalid_request", fresh.ID},
		{"an id that is not a UUID", pathOf("not-a-uuid"), json, `{"brief":"x"}`, 404, "not_found", uuid.Nil},
		{"an id in another spelling", pathOf(strings.ToUpper(strings.ReplaceAll(fresh.ID.String(), "-", ""))), json, `{"brief":"x"}`, 404, "not_found", uuid.Nil},
		{"an unknown campaign", pathOf(uuid.NewString()), json, `{"brief":"x"}`, 404, "not_found", uuid.Nil},
		{"a brief on a campaign that has a conversation", pathOf(withConversation.ID.String()), json, `{"brief":"x"}`, 422, "conversation_exists", withConversation.ID},
		{"a message without a conversation", pathOf(fresh.ID.String()), json, `{"message":"x"}`, 422, "no_conversation", fresh.ID},
		{"an answer without a conversation", pathOf(fresh.ID.String()), json, `{"answer":"x"}`, 422, "no_conversation", fresh.ID},
		{"an answer when no question is pending", pathOf(withConversation.ID.String()), json, `{"answer":"x"}`, 422, "no_question", withConversation.ID},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := e.postRaw(tc.path, tc.contentType, tc.body)
			if r.status != tc.status {
				t.Fatalf("status = %d, want %d: %s", r.status, tc.status, r.body)
			}
			if got := r.problem(t); got != tc.code {
				t.Errorf("code = %q, want %q", got, tc.code)
			}
			if tc.campaign != uuid.Nil {
				want := 0
				if tc.campaign == withConversation.ID {
					want = runsBefore
				}
				if l := e.lease(tc.campaign); l.RunID != nil || l.Until != nil || l.Runs != want {
					t.Errorf("lease = %+v, want it free and %d runs counted: a refused request is not a run", l, want)
				}
			}
		})
	}
	if got := len(e.Script.Requests()); got != 1 {
		t.Errorf("the model was called %d times, want only the one real run's", got)
	}
}

func TestCompose_ABodyOf1000CharactersIsAccepted(t *testing.T) {
	// A hundred bytes short of the byte limit a careless check would use is
	// not the point; characters are counted, not bytes: 1000 of two bytes.
	e := newEnv(t, []llm.Step{llm.Reply(tools(proposeCall("toolu_1")))})
	c := e.draft(1)

	frames := e.open(c.ID, `{"brief":"`+strings.Repeat("ş", 1000)+`"}`).all(t)

	if got := eventData(t, frames, "done")["end"]; got != "proposed" {
		t.Errorf("done = %v, want proposed", got)
	}
}

func TestCompose_WithoutASessionIsUnauthenticated(t *testing.T) {
	e := newEnv(t, nil, func(o *envOptions) { o.withoutAuth = true })
	c := e.draft(1)

	r := e.post(c.ID.String(), `{"brief":"x"}`)

	if r.status != http.StatusUnauthorized || r.problem(t) != "unauthenticated" {
		t.Errorf("%d %s, want 401 unauthenticated: a compose is a paid model call, so the handler checks for itself", r.status, r.body)
	}
	if l := e.lease(c.ID); l.RunID != nil || l.Runs != 0 {
		t.Errorf("lease = %+v", l)
	}
}

// Row 7, the semaphore: the 9th run is refused, here the 2nd of 1.
func TestCompose_WhenEveryRunSlotIsTakenTheNextRequestIsRefusedWith503(t *testing.T) {
	e := newEnv(t, []llm.Step{llm.Reply(tools(proposeCall("toolu_1")))}, func(o *envOptions) {
		o.runner = func(r *runner.Options) { r.MaxRuns = 1 }
	})
	first, second := e.draft(1), e.draft(2)
	e.Gate.hold(1)
	running := e.open(first.ID, `{"brief":`+jsonString(exampleBrief)+`}`)
	e.Gate.waitEntered(t, 1)

	r := e.post(second.ID.String(), `{"brief":`+jsonString(exampleBrief)+`}`)

	if r.status != http.StatusServiceUnavailable || r.problem(t) != "busy" {
		t.Fatalf("%d %s, want 503 busy", r.status, r.body)
	}
	if got := r.header.Get("Retry-After"); got != "5" {
		t.Errorf("Retry-After = %q, want 5", got)
	}
	if l := e.lease(second.ID); l.RunID != nil || l.Runs != 0 {
		t.Errorf("a refused request took the lease: %+v", l)
	}
	if got := e.metric("composer_runner_rejected_total", map[string]string{"reason": "busy"}); got != 1 {
		t.Errorf("composer_runner_rejected_total{reason=busy} = %v, want 1", got)
	}
	if got := e.metric("composer_runner_active", nil); got != 1 {
		t.Errorf("composer_runner_active = %v, want 1", got)
	}

	// The slot frees when the run ends.
	e.Gate.open()
	running.all(t)
	e.settled()
}
