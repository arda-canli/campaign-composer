package crmclient_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"

	"github.com/arda-canli/campaign-composer/internal/crm/contract"
	"github.com/arda-canli/campaign-composer/internal/crmclient"
	"github.com/arda-canli/campaign-composer/internal/platform/config"
	"github.com/arda-canli/campaign-composer/internal/platform/httpx"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

const token = "crmclient-test-token-0123456789"

func ptr[T any](v T) *T { return &v }

var rule = segment.Rule{Conditions: []segment.Condition{
	{Type: segment.TypeAttribute, Field: "city", Op: segment.OpIn, Values: []string{"İstanbul"}},
}}

func newClient(t *testing.T, baseURL string, mutate ...func(*crmclient.Options)) *crmclient.Client {
	t.Helper()
	o := crmclient.Options{BaseURL: baseURL, Token: config.Secret(token)}
	for _, m := range mutate {
		m(&o)
	}
	c, err := crmclient.New(o)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// fake serves one canned handler and remembers the last request with its body.
type fake struct {
	*httptest.Server
	calls atomic.Int64
	last  atomic.Pointer[seen]
}

type seen struct {
	Method, Path, RawQuery string
	Header                 http.Header
	Body                   []byte
}

func newFake(t *testing.T, h http.HandlerFunc) *fake {
	t.Helper()
	f := &fake{}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.calls.Add(1)
		body, _ := io.ReadAll(r.Body)
		f.last.Store(&seen{Method: r.Method, Path: r.URL.EscapedPath(), RawQuery: r.URL.RawQuery, Header: r.Header.Clone(), Body: body})
		h(w, r)
	}))
	t.Cleanup(f.Close)
	return f
}

func respond(status int, header http.Header, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		for k, v := range header {
			w.Header()[k] = v
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}
}

func problemJSON(status int, p httpx.Problem) http.HandlerFunc {
	p.Status = status
	b, _ := json.Marshal(p)
	return respond(status, http.Header{"Content-Type": {"application/problem+json"}}, string(b))
}

func TestNewValidatesOptions(t *testing.T) {
	tests := map[string]crmclient.Options{
		"no base url":   {Token: token},
		"no scheme":     {BaseURL: "crm:8070", Token: token},
		"wrong scheme":  {BaseURL: "ftp://crm", Token: token},
		"no host":       {BaseURL: "http://", Token: token},
		"unparseable":   {BaseURL: "http://%zz", Token: token},
		"no token":      {BaseURL: "http://crm:8070"},
		"negative time": {BaseURL: "http://crm:8070", Token: token, Timeout: -time.Second},
	}
	for name, o := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := crmclient.New(o); err == nil {
				t.Fatal("New accepted invalid options")
			}
		})
	}
}

func TestNewErrorDoesNotEchoTheToken(t *testing.T) {
	_, err := crmclient.New(crmclient.Options{BaseURL: "nope", Token: "super-secret-token"})
	if err == nil || strings.Contains(err.Error(), "super-secret-token") {
		t.Fatalf("err = %v", err)
	}
}

// Each method must send the request the CRM's contract describes. The fake
// answers 200 with a body that method can read.
func TestRequestShapes(t *testing.T) {
	id := uuid.MustParse("11111111-2222-4333-8444-555555555555")
	after := uuid.MustParse("aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee")
	f := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		replies := map[string]string{
			"/v1/audience/schema": `{"catalog":{},"tool_schema":{},"today":"2026-11-20","customers":1}`,
			"/v1/audience/count":  `{"rule":{"conditions":[]},"description":"","total":0,"sms":0,"email":0,"max_first_name_len":{"sms":0,"email":0}}`,
			"/v1/audience/sample": `{"customers":[]}`,
			"/v1/customers":       `{"customers":[]}`,
			"/v1/audience/export": `{"recipients":[],"next":null}`,
			"/v1/consents/check":  `{"consented":[]}`,
		}
		body, ok := replies[r.URL.Path]
		if !ok { // the consents update
			body = `{"sms":true,"email":false}`
		}
		respond(http.StatusOK, nil, body)(w, r)
	})
	c := newClient(t, f.URL+"/") // a trailing slash must not double up
	ctx := t.Context()

	tests := []struct {
		name       string
		call       func() error
		method     string
		path, rawQ string
		body       any // decoded into the same type and compared
	}{
		{"schema", func() error { _, err := c.Schema(ctx); return err }, "GET", "/v1/audience/schema", "", nil},
		{"count", func() error { _, err := c.Count(ctx, rule); return err }, "POST", "/v1/audience/count", "", &contract.RuleRequest{Rule: rule}},
		{"sample", func() error { _, err := c.Sample(ctx, rule, 3, "s"); return err }, "POST", "/v1/audience/sample", "",
			&contract.SampleRequest{Rule: rule, Limit: 3, Seed: "s"}},
		{"find", func() error { _, err := c.FindCustomers(ctx, "Ayşe & co", 2); return err }, "GET", "/v1/customers", "limit=2&query=Ay%C5%9Fe+%26+co", nil},
		{"export first page", func() error { _, _, err := c.Export(ctx, rule, "sms", nil, 500); return err }, "POST", "/v1/audience/export", "",
			&contract.ExportRequest{Rule: rule, Channel: "sms", Limit: 500}},
		{"export next page", func() error { _, _, err := c.Export(ctx, rule, "email", &after, 500); return err }, "POST", "/v1/audience/export", "",
			&contract.ExportRequest{Rule: rule, Channel: "email", After: &after, Limit: 500}},
		{"consents check", func() error { _, err := c.ConsentedIDs(ctx, "sms", []uuid.UUID{id}); return err }, "POST", "/v1/consents/check", "",
			&contract.ConsentCheckRequest{Channel: "sms", CustomerIDs: []uuid.UUID{id}}},
		{"consents update", func() error { _, err := c.SetConsent(ctx, id, ptr(false), nil); return err }, "PATCH", "/v1/customers/" + id.String() + "/consents", "",
			&contract.ConsentPatch{SMS: ptr(false)}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.call(); err != nil {
				t.Fatal(err)
			}

			r := f.last.Load()
			if r.Method != tc.method || r.Path != tc.path || r.RawQuery != tc.rawQ {
				t.Errorf("request = %s %s?%s, want %s %s?%s", r.Method, r.Path, r.RawQuery, tc.method, tc.path, tc.rawQ)
			}
			if got := r.Header.Get("Authorization"); got != "Bearer "+token {
				t.Errorf("Authorization = %q", got)
			}
			if got := r.Header.Get("Accept"); got != "application/json" {
				t.Errorf("Accept = %q", got)
			}
			if tc.body == nil {
				if len(r.Body) != 0 || r.Header.Get("Content-Type") != "" {
					t.Errorf("a %s sent a body or Content-Type: %q", tc.method, r.Body)
				}
				return
			}
			if got := r.Header.Get("Content-Type"); got != "application/json" {
				t.Errorf("Content-Type = %q", got)
			}
			got := newOf(tc.body)
			if err := json.Unmarshal(r.Body, got); err != nil {
				t.Fatalf("body is not the contract's request: %v\n%s", err, r.Body)
			}
			if diff := cmp.Diff(tc.body, got); diff != "" {
				t.Errorf("body (-want +got):\n%s", diff)
			}
			if got := r.Header.Get("X-Request-ID"); got != "" {
				t.Errorf("X-Request-ID = %q with no id in the context, want none", got)
			}
		})
	}
}

// newOf returns a pointer to a new zero value of the same type as ptr.
func newOf(ptr any) any {
	switch ptr.(type) {
	case *contract.RuleRequest:
		return &contract.RuleRequest{}
	case *contract.SampleRequest:
		return &contract.SampleRequest{}
	case *contract.ExportRequest:
		return &contract.ExportRequest{}
	case *contract.ConsentCheckRequest:
		return &contract.ConsentCheckRequest{}
	case *contract.ConsentPatch:
		return &contract.ConsentPatch{}
	}
	panic("newOf: unknown request type")
}

func TestCallsForwardTheRequestID(t *testing.T) {
	f := newFake(t, respond(http.StatusOK, nil, `{"rule":{"conditions":[]}}`))
	c := newClient(t, f.URL)

	// httpx.RequestID is the only thing that puts an id into a context, so
	// drive the client from inside a handler wrapped by it.
	h := httpx.Chain(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		if _, err := c.Count(r.Context(), rule); err != nil {
			t.Error(err)
		}
	}), httpx.RequestID())
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", http.NoBody)
	req.Header.Set("X-Request-ID", "req-from-the-api")
	h.ServeHTTP(httptest.NewRecorder(), req)

	if got := f.last.Load().Header.Get("X-Request-ID"); got != "req-from-the-api" {
		t.Errorf("X-Request-ID = %q, want the caller's id forwarded", got)
	}
}

func TestResponsesDecodeIntoTheirTypes(t *testing.T) {
	id1, id2 := uuid.New(), uuid.New()
	ts := time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)

	t.Run("count", func(t *testing.T) {
		f := newFake(t, respond(http.StatusOK, nil, `{"rule":{"conditions":[{"type":"attribute","field":"city","op":"in","values":["İstanbul"]}]},
			"description":"city is İstanbul","total":9,"sms":7,"email":5,"both":4,"max_first_name_len":{"sms":11,"email":13},
			"non_gsm_names":{"sms":3,"email":0},
			"languages":[{"language":"tr","total":6,"sms":5,"email":3},{"language":"en","total":3,"sms":2,"email":2}]}`))

		got, err := newClient(t, f.URL).Count(t.Context(), rule)

		want := crmclient.Count{
			Rule: rule, Description: "city is İstanbul", Total: 9, SMS: 7, Email: 5, Both: 4,
			MaxFirstNameLen: crmclient.ChannelInts{SMS: 11, Email: 13},
			NonGSMNames:     &crmclient.ChannelInts{SMS: 3, Email: 0},
			Languages: []crmclient.LanguageCount{
				{Language: "tr", Total: 6, SMS: 5, Email: 3},
				{Language: "en", Total: 3, SMS: 2, Email: 2},
			},
		}
		if err != nil {
			t.Fatal(err)
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("(-want +got):\n%s", diff)
		}
	})
	// A CRM that predates the field leaves it out: unknown, which is not the
	// zero that "nobody has such a name" would be.
	t.Run("count without non_gsm_names is unknown, not zero", func(t *testing.T) {
		f := newFake(t, respond(http.StatusOK, nil, `{"rule":{"conditions":[{"type":"attribute","field":"city","op":"in","values":["İstanbul"]}]},
			"description":"city is İstanbul","total":9,"sms":7,"email":5,"both":4,"max_first_name_len":{"sms":11,"email":13}}`))

		got, err := newClient(t, f.URL).Count(t.Context(), rule)

		if err != nil {
			t.Fatal(err)
		}
		if got.NonGSMNames != nil {
			t.Errorf("NonGSMNames = %+v, want nil (unknown) for an answer without the field", got.NonGSMNames)
		}
	})
	// A CRM that predates the field leaves it out: unknown (nil), which is not
	// the empty list that "nobody speaks anything" would be.
	t.Run("count without languages is unknown, not empty", func(t *testing.T) {
		f := newFake(t, respond(http.StatusOK, nil, `{"rule":{"conditions":[{"type":"attribute","field":"city","op":"in","values":["İstanbul"]}]},
			"description":"city is İstanbul","total":9,"sms":7,"email":5,"both":4,"max_first_name_len":{"sms":11,"email":13}}`))

		got, err := newClient(t, f.URL).Count(t.Context(), rule)

		if err != nil {
			t.Fatal(err)
		}
		if got.Languages != nil {
			t.Errorf("Languages = %+v, want nil (unknown) for an answer without the field", got.Languages)
		}
	})
	t.Run("export", func(t *testing.T) {
		f := newFake(t, respond(http.StatusOK, nil, `{"recipients":[{"id":"`+id1.String()+`","first_name":"Ayşe","address":"+905550000001","language":"tr"}],"next":"`+id2.String()+`"}`))

		page, next, err := newClient(t, f.URL).Export(t.Context(), rule, "sms", nil, 1)

		if err != nil {
			t.Fatal(err)
		}
		if diff := cmp.Diff([]crmclient.Recipient{{ID: id1, FirstName: "Ayşe", Address: "+905550000001", Language: "tr"}}, page); diff != "" {
			t.Errorf("page (-want +got):\n%s", diff)
		}
		if next == nil || *next != id2 {
			t.Errorf("next = %v, want %v", next, id2)
		}
	})
	t.Run("export, last page", func(t *testing.T) {
		f := newFake(t, respond(http.StatusOK, nil, `{"recipients":[],"next":null}`))

		page, next, err := newClient(t, f.URL).Export(t.Context(), rule, "sms", nil, 1)

		if err != nil || len(page) != 0 || next != nil {
			t.Errorf("page = %v, next = %v, err = %v; want an empty page and no next", page, next, err)
		}
	})
	t.Run("sample and lookups", func(t *testing.T) {
		body := `{"customers":[{"id":"` + id1.String() + `","first_name":"Ayşe","last_initial":"Y","city":"İstanbul","email":"a***@example.com","phone":"+90555*****01",
			"sms_consent":true,"email_consent":false,"last_cart_add":"2026-11-10T12:00:00Z","last_purchase":null}]}`
		f := newFake(t, respond(http.StatusOK, nil, body))
		want := []crmclient.Customer{{
			ID: id1, FirstName: "Ayşe", LastInitial: "Y", City: "İstanbul", Email: "a***@example.com", Phone: "+90555*****01",
			SMSConsent: true, LastCartAdd: &ts,
		}}
		c := newClient(t, f.URL)

		sample, err := c.Sample(t.Context(), rule, 1, "")
		if err != nil {
			t.Fatal(err)
		}
		found, err := c.FindCustomers(t.Context(), "Ayşe", 1)
		if err != nil {
			t.Fatal(err)
		}

		for name, got := range map[string][]crmclient.Customer{"sample": sample, "find": found} {
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("%s (-want +got):\n%s", name, diff)
			}
		}
	})
	t.Run("consents", func(t *testing.T) {
		f := newFake(t, respond(http.StatusOK, nil, `{"consented":["`+id1.String()+`"]}`))
		got, err := newClient(t, f.URL).ConsentedIDs(t.Context(), "sms", []uuid.UUID{id1, id2})
		if err != nil || len(got) != 1 || got[0] != id1 {
			t.Errorf("ConsentedIDs = %v, %v", got, err)
		}

		f = newFake(t, respond(http.StatusOK, nil, `{"sms":false,"email":true}`))
		state, err := newClient(t, f.URL).SetConsent(t.Context(), id1, ptr(false), nil)
		if err != nil || state != (crmclient.ConsentState{SMS: false, Email: true}) {
			t.Errorf("SetConsent = %+v, %v", state, err)
		}
	})
	t.Run("schema", func(t *testing.T) {
		cat := segment.DefaultCatalog([]string{"İstanbul"})
		b, _ := json.Marshal(contract.Schema{Catalog: cat, ToolSchema: segment.ToolSchema(cat), Today: "2026-11-20", Customers: 5000})
		f := newFake(t, respond(http.StatusOK, nil, string(b)))

		got, err := newClient(t, f.URL).Schema(t.Context())

		if err != nil {
			t.Fatal(err)
		}
		if diff := cmp.Diff(cat, got.Catalog); diff != "" {
			t.Errorf("catalog (-want +got):\n%s", diff)
		}
		if got.Today != "2026-11-20" || got.Customers != 5000 || got.ToolSchema["type"] != "object" {
			t.Errorf("schema = %+v", got)
		}
	})
}

func TestFindCustomersEscapesTheQuery(t *testing.T) {
	f := newFake(t, respond(http.StatusOK, nil, `{"customers":[]}`))

	_, _ = newClient(t, f.URL).FindCustomers(t.Context(), "a@b.com&limit=99#x", 3)

	if got := f.last.Load().RawQuery; got != "limit=3&query=a%40b.com%26limit%3D99%23x" {
		t.Errorf("query = %q, want the text as one escaped value", got)
	}
}

func TestErrorsAreTyped(t *testing.T) {
	invalidRule := httpx.Problem{
		Code: contract.CodeInvalidRule, Detail: "the audience rule has 2 problem(s); see errors",
		Errors: []httpx.FieldError{
			{Field: "conditions[0].field", Code: "unknown_field", Message: `unknown attribute field "planet"`},
			{Field: "conditions[1].days", Code: "out_of_range", Message: "days must be between 1 and 365, got 9999"},
		},
	}

	t.Run("422 invalid_rule carries the field errors", func(t *testing.T) {
		f := newFake(t, problemJSON(http.StatusUnprocessableEntity, invalidRule))

		_, err := newClient(t, f.URL).Count(t.Context(), rule)

		var inv *crmclient.InvalidRuleError
		if !errors.As(err, &inv) {
			t.Fatalf("err = %v, want *InvalidRuleError", err)
		}
		want := []segment.FieldError{
			{Path: "conditions[0].field", Code: "unknown_field", Message: `unknown attribute field "planet"`},
			{Path: "conditions[1].days", Code: "out_of_range", Message: "days must be between 1 and 365, got 9999"},
		}
		if diff := cmp.Diff(want, inv.Errors); diff != "" {
			t.Errorf("errors (-want +got):\n%s", diff)
		}
	})

	t.Run("every rule-taking method reports it", func(t *testing.T) {
		f := newFake(t, problemJSON(http.StatusUnprocessableEntity, invalidRule))
		c := newClient(t, f.URL)
		calls := map[string]func() error{
			"count":  func() error { _, err := c.Count(t.Context(), rule); return err },
			"sample": func() error { _, err := c.Sample(t.Context(), rule, 1, ""); return err },
			"export": func() error { _, _, err := c.Export(t.Context(), rule, "sms", nil, 1); return err },
		}
		for name, call := range calls {
			var inv *crmclient.InvalidRuleError
			if err := call(); !errors.As(err, &inv) {
				t.Errorf("%s: err = %v, want *InvalidRuleError", name, err)
			}
		}
	})

	t.Run("404 not_found", func(t *testing.T) {
		f := newFake(t, problemJSON(http.StatusNotFound, httpx.Problem{Code: contract.CodeNotFound, Detail: "customer not found"}))

		_, err := newClient(t, f.URL).SetConsent(t.Context(), uuid.New(), ptr(true), nil)

		var nf *crmclient.NotFoundError
		if !errors.As(err, &nf) || nf.Detail != "customer not found" {
			t.Fatalf("err = %v, want *NotFoundError", err)
		}
	})

	t.Run("a 404 that is no problem document is a wrong URL, not a missing customer", func(t *testing.T) {
		f := newFake(t, respond(http.StatusNotFound, http.Header{"Content-Type": {"text/plain"}}, "404 page not found"))

		_, err := newClient(t, f.URL).SetConsent(t.Context(), uuid.New(), ptr(true), nil)

		var req *crmclient.RequestError
		if !errors.As(err, &req) || req.Status != 404 {
			t.Fatalf("err = %v, want *RequestError{Status: 404}", err)
		}
	})

	t.Run("other 4xx are request errors with the code and fields", func(t *testing.T) {
		tests := []struct {
			status int
			p      httpx.Problem
		}{
			{401, httpx.Problem{Code: contract.CodeUnauthorized, Detail: "missing or invalid bearer token"}},
			{400, httpx.Problem{Code: contract.CodeInvalidRequest, Detail: "request body is not valid JSON"}},
			{413, httpx.Problem{Code: contract.CodeInvalidRequest, Detail: "request body must not exceed 262144 bytes"}},
			{422, httpx.Problem{Code: contract.CodeInvalidRequest, Detail: "the request has 1 invalid field(s)",
				Errors: []httpx.FieldError{{Field: "limit", Code: "out_of_range", Message: "limit must be between 1 and 10, got 11"}}}},
		}
		for _, tc := range tests {
			f := newFake(t, problemJSON(tc.status, tc.p))

			_, err := newClient(t, f.URL).Sample(t.Context(), rule, 11, "")

			var req *crmclient.RequestError
			if !errors.As(err, &req) {
				t.Fatalf("%d: err = %v, want *RequestError", tc.status, err)
			}
			if req.Status != tc.status || req.Code != tc.p.Code || req.Detail != tc.p.Detail {
				t.Errorf("%d: error = %+v", tc.status, req)
			}
			if diff := cmp.Diff(tc.p.Errors, req.Fields); diff != "" {
				t.Errorf("%d: fields (-want +got):\n%s", tc.status, diff)
			}
		}
	})

	t.Run("5xx, 408 and 429 are unavailable", func(t *testing.T) {
		for _, status := range []int{500, 502, 503, 504, 408, 429} {
			f := newFake(t, problemJSON(status, httpx.Problem{Code: contract.CodeUnavailable}))

			_, err := newClient(t, f.URL).Count(t.Context(), rule)

			var un *crmclient.UnavailableError
			if !errors.As(err, &un) || un.Status != status {
				t.Errorf("%d: err = %v, want *UnavailableError{Status: %d}", status, err, status)
			}
		}
	})

	t.Run("a closed port is unavailable", func(t *testing.T) {
		ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		addr := ln.Addr().String()
		_ = ln.Close()

		_, err = newClient(t, "http://"+addr).Count(t.Context(), rule)

		var un *crmclient.UnavailableError
		if !errors.As(err, &un) || un.Status != 0 || un.Err == nil {
			t.Fatalf("err = %v, want *UnavailableError with a network cause and no status", err)
		}
	})

	t.Run("the client's own timeout is unavailable", func(t *testing.T) {
		release := make(chan struct{})
		f := newFake(t, func(_ http.ResponseWriter, r *http.Request) {
			select {
			case <-r.Context().Done():
			case <-release:
			}
		})
		t.Cleanup(func() { close(release) })
		c := newClient(t, f.URL, func(o *crmclient.Options) { o.Timeout = 50 * time.Millisecond })

		_, err := c.Count(t.Context(), rule)

		var un *crmclient.UnavailableError
		if !errors.As(err, &un) || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("err = %v, want *UnavailableError wrapping context.DeadlineExceeded", err)
		}
	})

	t.Run("a caller who gave up is unavailable and says why", func(t *testing.T) {
		f := newFake(t, respond(http.StatusOK, nil, `{}`))
		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		_, err := newClient(t, f.URL).Count(ctx, rule)

		var un *crmclient.UnavailableError
		if !errors.As(err, &un) || !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want *UnavailableError wrapping context.Canceled", err)
		}
	})

	t.Run("a success nobody can read is unavailable", func(t *testing.T) {
		for name, body := range map[string]string{"not json": "<html>", "empty": "", "wrong shape": `[1,2]`} {
			f := newFake(t, respond(http.StatusOK, nil, body))

			_, err := newClient(t, f.URL).Count(t.Context(), rule)

			var un *crmclient.UnavailableError
			if !errors.As(err, &un) || un.Status != http.StatusOK || un.Err == nil {
				t.Errorf("%s: err = %v, want *UnavailableError{Status: 200, Err: ...}", name, err)
			}
		}
	})

	t.Run("a redirect is not followed", func(t *testing.T) {
		var elsewhere atomic.Int64
		target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { elsewhere.Add(1) }))
		t.Cleanup(target.Close)
		f := newFake(t, respond(http.StatusTemporaryRedirect, http.Header{"Location": {target.URL}}, ``))

		_, err := newClient(t, f.URL).Count(t.Context(), rule)

		var un *crmclient.UnavailableError
		if !errors.As(err, &un) || un.Status != http.StatusTemporaryRedirect {
			t.Fatalf("err = %v, want *UnavailableError{Status: 307}", err)
		}
		if elsewhere.Load() != 0 {
			t.Error("the redirect was followed, and the bearer token went with it")
		}
	})

	t.Run("an unbounded response is cut off", func(t *testing.T) {
		f := newFake(t, func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"description":"`))
			chunk := []byte(strings.Repeat("x", 1<<20))
			for range 8 {
				_, _ = w.Write(chunk)
			}
		})

		_, err := newClient(t, f.URL).Count(t.Context(), rule)

		var un *crmclient.UnavailableError
		if !errors.As(err, &un) {
			t.Fatalf("err = %v, want *UnavailableError", err)
		}
	})
}

// A lookup's URL carries the search term, an email address perhaps. net/http
// repeats the URL in the errors it returns, so the client must not pass those
// on: callers log what the client returns.
func TestNetworkErrorsDoNotRepeatTheSearchTerm(t *testing.T) {
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()

	_, err = newClient(t, "http://"+addr).FindCustomers(t.Context(), "ayse@example.com", 1)

	var un *crmclient.UnavailableError
	if !errors.As(err, &un) {
		t.Fatalf("err = %v, want *UnavailableError", err)
	}
	if strings.Contains(err.Error(), "ayse") {
		t.Errorf("the error repeats the search term: %v", err)
	}
}

func TestTheClientNeverRetries(t *testing.T) {
	f := newFake(t, problemJSON(http.StatusServiceUnavailable, httpx.Problem{Code: contract.CodeUnavailable}))

	_, _ = newClient(t, f.URL).Count(t.Context(), rule)

	if got := f.calls.Load(); got != 1 {
		t.Errorf("the server saw %d requests, want 1: callers own the retry policy", got)
	}
}

func TestRequestErrorDetailIsBounded(t *testing.T) {
	f := newFake(t, problemJSON(http.StatusBadRequest, httpx.Problem{Code: contract.CodeInvalidRequest, Detail: strings.Repeat("d", 5000)}))

	_, err := newClient(t, f.URL).Count(t.Context(), rule)

	var req *crmclient.RequestError
	if !errors.As(err, &req) || len(req.Detail) > 512 {
		t.Fatalf("err = %v; detail must be capped at 512 bytes", err)
	}
}

// Error messages end up in logs, and a rule's values or a field's message can
// echo what a marketer typed, an email address included. They carry paths and
// codes only; the full messages stay on the typed fields for the caller to use.
func TestErrorMessagesAreSafeToLog(t *testing.T) {
	const secret = "ayse@example.com"
	errs := []error{
		&crmclient.InvalidRuleError{Errors: []segment.FieldError{{Path: "conditions[0].values[0]", Code: "unknown_value", Message: `"` + secret + `" is not a known city`}}},
		&crmclient.RequestError{Status: 422, Code: "invalid_request", Detail: "the request has 1 invalid field(s)",
			Fields: []httpx.FieldError{{Field: "query", Code: "too_short", Message: "typed " + secret}}},
		&crmclient.NotFoundError{Detail: "customer not found"},
		&crmclient.UnavailableError{Status: 503},
		&crmclient.UnavailableError{Err: context.DeadlineExceeded},
	}
	for _, err := range errs {
		msg := err.Error()
		if msg == "" || strings.Contains(msg, secret) || strings.Contains(msg, token) {
			t.Errorf("%T message = %q", err, msg)
		}
	}
	if !strings.Contains(errs[0].Error(), "conditions[0].values[0]") || !strings.Contains(errs[0].Error(), "unknown_value") {
		t.Errorf("an invalid-rule error should name the paths and codes: %q", errs[0].Error())
	}
	if !errors.Is(errs[4], context.DeadlineExceeded) {
		t.Error("UnavailableError must unwrap to its cause")
	}
}

func TestConnectionsAreReused(t *testing.T) {
	// Every outcome must leave the connection reusable, which means the body
	// is always read to the end and closed.
	tests := map[string]http.HandlerFunc{
		"200": respond(http.StatusOK, nil, `{"rule":{"conditions":[]}}`),
		"422": problemJSON(http.StatusUnprocessableEntity, httpx.Problem{Code: contract.CodeInvalidRule}),
		"404": respond(http.StatusNotFound, nil, strings.Repeat("x", 4096)),
		"503": problemJSON(http.StatusServiceUnavailable, httpx.Problem{Code: contract.CodeUnavailable}),
	}
	for name, h := range tests {
		t.Run(name, func(t *testing.T) {
			f := newFake(t, h)
			c := newClient(t, f.URL)

			reused := 0
			for range 10 {
				ctx := httptrace.WithClientTrace(t.Context(), &httptrace.ClientTrace{
					GotConn: func(info httptrace.GotConnInfo) {
						if info.Reused {
							reused++
						}
					},
				})
				_, _ = c.Count(ctx, rule)
			}
			if reused != 9 {
				t.Errorf("%d of 10 calls reused a connection, want 9 (all but the first)", reused)
			}
		})
	}
}
