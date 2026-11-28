package proposal_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/google/go-cmp/cmp"

	"github.com/arda-canli/campaign-composer/internal/composer/proposal"
	"github.com/arda-canli/campaign-composer/internal/content"
	"github.com/arda-canli/campaign-composer/internal/crmclient"
	"github.com/arda-canli/campaign-composer/internal/platform/httpx"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

const exampleBrief = "Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki kullanıcılara %30 indirim hatırlatması gönder. Samimi ama kısa olsun."

var cities = []string{"İstanbul", "Ankara", "İzmir", "Şanlıurfa", "Bartın"}

func catalog() segment.Catalog { return segment.DefaultCatalog(cities) }

func ptr[T any](v T) *T { return &v }

type obj = map[string]any

// fakeCounter stands in for the CRM: it answers with a canned count and
// records what it was asked.
type fakeCounter struct {
	count crmclient.Count
	err   error
	rules []segment.Rule
	ctxOK bool
}

type ctxKey struct{}

func newCounter() *fakeCounter {
	return &fakeCounter{count: crmclient.Count{
		Total: 1284, SMS: 1100, Email: 1200,
		MaxFirstNameLen: crmclient.ChannelInts{SMS: 9, Email: 9},
		// No name has a letter outside GSM-7, unless a test says so.
		NonGSMNames: &crmclient.ChannelInts{},
	}}
}

func (f *fakeCounter) Count(ctx context.Context, r segment.Rule) (crmclient.Count, error) {
	f.rules = append(f.rules, r)
	f.ctxOK = ctx.Value(ctxKey{}) == "marker"
	return f.count, f.err
}

// validInput is the example brief's proposal, the way Claude would send it:
// a lower-case city, no min_count on the first event and a filler one on the
// second, Turkish copy with the one allowed variable.
func validInput() obj {
	return obj{
		"name": "Sepet hatırlatma %30",
		"rule": obj{"conditions": []any{
			obj{"type": "attribute", "field": "city", "op": "in", "values": []any{"istanbul"}},
			obj{"type": "event", "event": "cart_add", "op": "occurred_within_days", "days": 30},
			obj{"type": "event", "event": "purchase", "op": "not_occurred_within_days", "days": 30, "min_count": 1},
		}},
		"audience_summary": "Son 30 günde sepete ürün ekleyip alışveriş yapmayan İstanbul'daki müşteriler.",
		"channels":         []any{"sms", "email"},
		"language":         "tr",
		"sms_body":         "Selam {{first_name}}, sepetin seni bekliyor! %30 indirim, kaçırma.",
		"email_subject":    "{{first_name}}, sepetindeki ürünler seni bekliyor",
		"email_body":       "Merhaba {{first_name}},\n\nSepetinde bıraktığın ürünlerde bugün %30 indirim var.\n\nSevgiler",
	}
}

// field reads a string field of a fixture.
func field(in obj, k string) string {
	s, _ := in[k].(string)
	return s
}

func ruleJSON(conditions ...obj) obj {
	cs := make([]any, len(conditions))
	for i, c := range conditions {
		cs[i] = c
	}
	return obj{"conditions": cs}
}

var cartOnly = ruleJSON(obj{"type": "event", "event": "cart_add", "op": "occurred_within_days", "days": 30})

func encode(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func validate(t *testing.T, c *fakeCounter, in any, brief string) (proposal.Proposal, []proposal.Issue, error) {
	t.Helper()
	raw, ok := in.([]byte)
	if !ok {
		raw = encode(t, in)
	}
	ctx := context.WithValue(context.Background(), ctxKey{}, "marker")
	return proposal.Validate(ctx, raw, catalog(), c, brief)
}

// keys flattens issues to "field code", so tables do not depend on wording.
func keys(issues []proposal.Issue) []string {
	var out []string
	for _, is := range issues {
		out = append(out, is.Field+" "+is.Code)
	}
	return out
}

func codes(ws []proposal.Warning) []string {
	var out []string
	for _, w := range ws {
		out = append(out, w.Code)
	}
	return out
}

// worstLen is the rendered length of a template whose first name is n
// characters long, worked out independently of the code under test.
func worstLen(tpl string, n int) int {
	return utf8.RuneCountInString(strings.ReplaceAll(tpl, "{{first_name}}", strings.Repeat("x", n)))
}

func TestValidateCaseBriefProposal(t *testing.T) {
	c := newCounter()
	in := validInput()
	p, issues, err := validate(t, c, in, exampleBrief)
	if err != nil || len(issues) != 0 {
		t.Fatalf("err = %v, issues = %+v; want neither", err, issues)
	}

	wantRule := segment.Rule{Conditions: []segment.Condition{
		{Type: "attribute", Field: "city", Op: "in", Values: []string{"İstanbul"}},
		{Type: "event", Event: "cart_add", Op: "occurred_within_days", Days: ptr(30), MinCount: ptr(1)},
		{Type: "event", Event: "purchase", Op: "not_occurred_within_days", Days: ptr(30)},
	}}
	if diff := cmp.Diff(wantRule, p.Rule); diff != "" {
		t.Errorf("rule is not the normalised one (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]segment.Rule{wantRule}, c.rules); diff != "" {
		t.Errorf("the CRM must be asked once, with the normalised rule (-want +got):\n%s", diff)
	}
	if !c.ctxOK {
		t.Error("the caller's context did not reach the counter")
	}

	if want := segment.Describe(wantRule, catalog()); p.Description != want || !strings.Contains(want, "İstanbul") {
		t.Errorf("Description = %q, want segment.Describe's %q", p.Description, want)
	}
	if diff := cmp.Diff(c.count, p.Count); diff != "" {
		t.Errorf("Count is not the fresh one (-want +got):\n%s", diff)
	}
	if p.Name != in["name"] || p.Language != "tr" || p.SMSBody != in["sms_body"] || p.EmailBody != in["email_body"] {
		t.Errorf("the input was not carried over: %+v", p.Input)
	}
	if diff := cmp.Diff([]string{"sms", "email"}, p.Channels); diff != "" {
		t.Errorf("Channels (-want +got):\n%s", diff)
	}

	wantWorst := map[string]int{
		"sms_body":      worstLen(field(in, "sms_body"), 9),
		"email_subject": worstLen(field(in, "email_subject"), 9),
	}
	if diff := cmp.Diff(wantWorst, p.WorstCase); diff != "" {
		t.Errorf("WorstCase (-want +got):\n%s", diff)
	}

	if p.SMS == nil || p.SMS.Encoding != content.EncodingUCS2 || p.SMS.Units != wantWorst["sms_body"] || p.SMS.Parts != 1 {
		t.Errorf("SMS = %+v, want UCS-2, %d units, 1 part", p.SMS, wantWorst["sms_body"])
	}
	if diff := cmp.Diff([]string{"sms_ucs2"}, codes(p.Warnings)); diff != "" {
		t.Errorf("warnings (-want +got):\n%s", diff)
	}
}

func TestValidateReturnsAZeroProposalWhenThereAreIssues(t *testing.T) {
	in := validInput()
	in["name"] = ""
	p, issues, err := validate(t, newCounter(), in, exampleBrief)
	if err != nil || len(issues) == 0 {
		t.Fatalf("err = %v, issues = %+v; want issues", err, issues)
	}
	if diff := cmp.Diff(proposal.Proposal{}, p); diff != "" {
		t.Errorf("an unvalidated proposal must not be usable (-want +got):\n%s", diff)
	}
}

func TestValidateBounds(t *testing.T) {
	set := func(k string, v any) func(obj) { return func(in obj) { in[k] = v } }
	tests := []struct {
		name   string
		mutate func(obj)
		want   []string
	}{
		{"name empty", set("name", ""), []string{"name required"}},
		{"name blank", set("name", "  \t"), []string{"name required"}},
		{"name 81 characters", set("name", strings.Repeat("ş", 81)), []string{"name too_long"}},
		{"name 80 characters", set("name", strings.Repeat("ş", 80)), nil},
		{"summary empty", set("audience_summary", ""), []string{"audience_summary required"}},
		{"summary 401 characters", set("audience_summary", strings.Repeat("ğ", 401)), []string{"audience_summary too_long"}},
		{"summary 400 characters", set("audience_summary", strings.Repeat("ğ", 400)), nil},
		{"language unknown", set("language", "de"), []string{"language invalid"}},
		{"language empty", set("language", ""), []string{"language required"}},
		{"language en", set("language", "en"), nil},
		{"no channels", set("channels", []any{}), []string{"channels channels"}},
		{"unknown channel", set("channels", []any{"push"}), []string{"channels channels"}},
		{"one good, one unknown channel", set("channels", []any{"sms", "push"}), []string{"channels channels"}},
		{"three channels", set("channels", []any{"sms", "email", "push"}), []string{"channels channels"}},
		{"a channel is case sensitive", set("channels", []any{"SMS"}), []string{"channels channels"}},
		{"duplicate channels are merged", set("channels", []any{"email", "sms", "email"}), nil},

		{"sms selected without a body", set("sms_body", ""), []string{"sms_body copy_mismatch"}},
		{"sms body of blanks", set("sms_body", "   "), []string{"sms_body copy_mismatch"}},
		{"email selected without a subject", set("email_subject", ""), []string{"email_subject copy_mismatch"}},
		{"email selected without a body", set("email_body", ""), []string{"email_body copy_mismatch"}},
		{"sms body for a proposal without sms", func(in obj) { in["channels"] = []any{"email"} }, []string{"sms_body copy_mismatch"}},
		{"email copy for a proposal without email", func(in obj) {
			in["channels"] = []any{"sms"}
		}, []string{"email_subject copy_mismatch", "email_body copy_mismatch"}},
		{"unselected copy that is blank is fine", func(in obj) {
			in["channels"] = []any{"sms"}
			in["email_subject"], in["email_body"] = "  ", ""
		}, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			in := validInput()
			tc.mutate(in)
			_, issues, err := validate(t, newCounter(), in, "")
			if err != nil {
				t.Fatalf("err = %v", err)
			}
			if diff := cmp.Diff(tc.want, keys(issues)); diff != "" {
				t.Errorf("issues (-want +got):\n%s", diff)
			}
		})
	}
}

func TestValidateStrictDecode(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(obj)
		want   []string
	}{
		{"unknown field", func(in obj) { in["tone"] = "friendly" }, []string{"tone unknown_field"}},
		{"two unknown fields", func(in obj) { in["tone"], in["extra"] = "x", 1 }, []string{"extra unknown_field", "tone unknown_field"}},
		{"wrong case of a field is unknown", func(in obj) { in["Name"] = "x" }, []string{"Name unknown_field"}},
		{"name is a number", func(in obj) { in["name"] = 5 }, []string{"name invalid_json_field"}},
		{"name is null", func(in obj) { in["name"] = nil }, []string{"name invalid_json_field"}},
		{"sms_body is an object", func(in obj) { in["sms_body"] = obj{} }, []string{"sms_body invalid_json_field"}},
		{"channels is a string", func(in obj) { in["channels"] = "sms" }, []string{"channels invalid_json_field"}},
		{"channels holds a number", func(in obj) { in["channels"] = []any{1} }, []string{"channels invalid_json_field"}},
		{"rule is a string", func(in obj) { in["rule"] = "city is Istanbul" }, []string{"rule invalid_json_field"}},
		{"rule is null", func(in obj) { in["rule"] = nil }, []string{"rule invalid_json_field"}},
		{"rule has an unknown key", func(in obj) {
			in["rule"] = obj{"conditions": cartOnly["conditions"], "or": []any{}}
		}, []string{"rule unknown_field"}},
		{"a condition has a string where a number goes", func(in obj) {
			in["rule"] = ruleJSON(obj{"type": "event", "event": "cart_add", "op": "occurred_within_days", "days": "30"})
		}, []string{"rule.conditions[0].days invalid_json_field"}},
		{"a missing rule is an empty rule", func(in obj) { delete(in, "rule") }, []string{"rule.conditions empty"}},
		{"a missing name is a required one", func(in obj) { delete(in, "name") }, []string{"name required"}},
		{"missing copy of an unselected channel is fine", func(in obj) {
			in["channels"] = []any{"sms"}
			delete(in, "email_subject")
			delete(in, "email_body")
		}, nil},
		{"several wrong types are all reported", func(in obj) {
			in["name"], in["language"], in["sms_body"] = 1, 2, 3
		}, []string{"name invalid_json_field", "language invalid_json_field", "sms_body invalid_json_field"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			in := validInput()
			tc.mutate(in)
			_, issues, err := validate(t, newCounter(), in, "")
			if err != nil {
				t.Fatalf("err = %v", err)
			}
			got := keys(issues)
			slices.Sort(got)
			want := slices.Clone(tc.want)
			slices.Sort(want)
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("issues (-want +got):\n%s", diff)
			}
		})
	}
}

func TestValidateTrailingDataIsAnIssue(t *testing.T) {
	raw := append(encode(t, validInput()), []byte(` {"name":"again"}`)...)
	_, issues, err := validate(t, newCounter(), raw, "")
	if err != nil {
		t.Fatalf("err = %v; trailing data after a whole object is for Claude to fix", err)
	}
	if len(issues) != 1 || issues[0].Code != "invalid" || !strings.Contains(issues[0].Message, "after") {
		t.Errorf("issues = %+v, want one about the data after the object", issues)
	}
}

func TestValidateRuleIssuesKeepThePath(t *testing.T) {
	in := validInput()
	in["rule"] = ruleJSON(
		obj{"type": "attribute", "field": "city", "op": "in", "values": []any{"Atlantis"}},
		obj{"type": "event", "event": "cart_add", "op": "occurred_within_days", "days": 9999},
	)
	c := newCounter()
	_, issues, err := validate(t, c, in, "")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"rule.conditions[0].values[0] " + segment.CodeUnknownValue,
		"rule.conditions[1].days " + segment.CodeOutOfRange,
	}
	if diff := cmp.Diff(want, keys(issues)); diff != "" {
		t.Errorf("issues (-want +got):\n%s", diff)
	}
	if !strings.Contains(issues[0].Message, "Atlantis") {
		t.Errorf("message %q does not say what was wrong", issues[0].Message)
	}
	if len(c.rules) != 0 {
		t.Errorf("the CRM was asked to count an invalid rule: %+v", c.rules)
	}
}

func TestValidateAudienceEmptyOnTheSelectedChannels(t *testing.T) {
	tests := []struct {
		name     string
		channels []any
		sms, em  int
		want     []string
	}{
		{"both channels empty", []any{"sms", "email"}, 0, 0, []string{"rule audience_empty"}},
		{"sms empty, email not", []any{"sms", "email"}, 0, 500, nil},
		{"sms only, sms empty", []any{"sms"}, 0, 500, []string{"rule audience_empty"}},
		{"email only, email empty", []any{"email"}, 500, 0, []string{"rule audience_empty"}},
		{"email only, sms empty", []any{"email"}, 0, 500, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			in := validInput()
			in["channels"] = tc.channels
			if len(tc.channels) == 1 {
				if tc.channels[0] == "sms" {
					in["email_subject"], in["email_body"] = "", ""
				} else {
					in["sms_body"] = ""
				}
			}
			c := newCounter()
			c.count.Total, c.count.SMS, c.count.Email = 5000, tc.sms, tc.em
			_, issues, err := validate(t, c, in, "")
			if err != nil {
				t.Fatal(err)
			}
			if diff := cmp.Diff(tc.want, keys(issues)); diff != "" {
				t.Errorf("issues (-want +got):\n%s", diff)
			}
			if len(issues) == 1 && !strings.Contains(issues[0].Message, "the audience is empty on the selected channels") {
				t.Errorf("message = %q", issues[0].Message)
			}
		})
	}
}

func TestValidateContentLimitsAreCheckedAfterPersonalisation(t *testing.T) {
	t.Run("sms 171 characters for the longest name", func(t *testing.T) {
		in := validInput()
		in["sms_body"] = strings.Repeat("a", 162) + "{{first_name}}" // 171 with a 9-character name
		_, issues, err := validate(t, newCounter(), in, "")
		if err != nil {
			t.Fatal(err)
		}
		// Even the fallback name ("Merhaba", 169) is too long, so content calls
		// it too_long; the message must still give the number that matters.
		if diff := cmp.Diff([]string{"sms_body too_long"}, keys(issues)); diff != "" {
			t.Fatalf("issues (-want +got):\n%s", diff)
		}
		const want = "sms_body is 171 characters for the longest first name in this audience (9 characters); the limit is 160"
		if issues[0].Message != want {
			t.Errorf("message = %q\nwant      %q", issues[0].Message, want)
		}
	})

	t.Run("fits with the fallback name, not with the longest", func(t *testing.T) {
		in := validInput()
		in["sms_body"] = strings.Repeat("a", 153) + "{{first_name}}" // 160 with "Merhaba", 162 with 9 characters
		_, issues, err := validate(t, newCounter(), in, "")
		if err != nil {
			t.Fatal(err)
		}
		if diff := cmp.Diff([]string{"sms_body too_long_worst_case"}, keys(issues)); diff != "" {
			t.Fatalf("issues (-want +got):\n%s", diff)
		}
		const want = "sms_body is 162 characters for the longest first name in this audience (9 characters); the limit is 160"
		if issues[0].Message != want {
			t.Errorf("message = %q\nwant      %q", issues[0].Message, want)
		}
	})

	t.Run("a body that fits the longest name", func(t *testing.T) {
		in := validInput()
		in["sms_body"] = strings.Repeat("a", 151) + "{{first_name}}" // 160 with 9 characters
		p, issues, err := validate(t, newCounter(), in, "")
		if err != nil || len(issues) != 0 {
			t.Fatalf("err = %v, issues = %+v", err, issues)
		}
		if p.WorstCase["sms_body"] != 160 {
			t.Errorf("WorstCase[sms_body] = %d, want 160", p.WorstCase["sms_body"])
		}
	})

	t.Run("names shorter than the fallback are sized by the fallback", func(t *testing.T) {
		in := validInput()
		in["sms_body"] = strings.Repeat("a", 150) + "{{first_name}}"
		c := newCounter()
		c.count.MaxFirstNameLen = crmclient.ChannelInts{SMS: 3, Email: 3}
		p, issues, err := validate(t, c, in, "")
		if err != nil || len(issues) != 0 {
			t.Fatalf("err = %v, issues = %+v", err, issues)
		}
		if p.WorstCase["sms_body"] != 157 { // 150 + len("Merhaba")
			t.Errorf("WorstCase[sms_body] = %d, want 157", p.WorstCase["sms_body"])
		}
	})

	t.Run("too long even without a name", func(t *testing.T) {
		in := validInput()
		in["sms_body"] = strings.Repeat("a", 161)
		_, issues, _ := validate(t, newCounter(), in, "")
		if len(issues) != 1 || issues[0].Code != content.CodeTooLong ||
			!strings.Contains(issues[0].Message, "161") || !strings.Contains(issues[0].Message, "160") {
			t.Errorf("issues = %+v, want one too_long naming 161 and 160", issues)
		}
	})

	t.Run("email subject 81 characters", func(t *testing.T) {
		in := validInput()
		in["email_subject"] = strings.Repeat("ş", 81)
		_, issues, _ := validate(t, newCounter(), in, "")
		if len(issues) != 1 || issues[0].Field != "email_subject" || issues[0].Code != content.CodeTooLong ||
			!strings.Contains(issues[0].Message, "81") || !strings.Contains(issues[0].Message, "80") {
			t.Errorf("issues = %+v, want one too_long on email_subject naming 81 and 80", issues)
		}
	})

	t.Run("unknown variable", func(t *testing.T) {
		in := validInput()
		in["email_body"] = "Merhaba {{last_name}}"
		_, issues, _ := validate(t, newCounter(), in, "")
		if len(issues) != 1 || issues[0].Field != "email_body" || issues[0].Code != content.CodeUnknownVariable ||
			!strings.Contains(issues[0].Message, "last_name") {
			t.Errorf("issues = %+v, want one unknown_variable on email_body naming last_name", issues)
		}
	})

	t.Run("malformed template", func(t *testing.T) {
		in := validInput()
		in["sms_body"] = "Merhaba {{first_name"
		_, issues, _ := validate(t, newCounter(), in, "")
		if diff := cmp.Diff([]string{"sms_body malformed_template"}, keys(issues)); diff != "" {
			t.Errorf("issues (-want +got):\n%s", diff)
		}
	})
}

func TestValidateWorstCaseUsesOnlyTheSelectedChannels(t *testing.T) {
	counts := crmclient.ChannelInts{SMS: 5, Email: 12}
	body := "Merhaba {{first_name}}"

	t.Run("both: each field is sized with its own channel's longest name", func(t *testing.T) {
		c := newCounter()
		c.count.MaxFirstNameLen = counts
		p, issues, err := validate(t, c, validInput(), "")
		if err != nil || len(issues) != 0 {
			t.Fatalf("err = %v, issues = %+v", err, issues)
		}
		want := map[string]int{
			// SMS names are 5 characters at most, so the fallback "Merhaba" (7) is the longer.
			"sms_body":      worstLen(field(validInput(), "sms_body"), 7),
			"email_subject": worstLen(field(validInput(), "email_subject"), 12),
		}
		if diff := cmp.Diff(want, p.WorstCase); diff != "" {
			t.Errorf("WorstCase (-want +got):\n%s", diff)
		}
	})

	t.Run("an sms that fits the sms audience but not the email audience is valid", func(t *testing.T) {
		in := validInput()
		in["sms_body"] = strings.Repeat("a", 151) + "{{first_name}}" // 158 with 5 or fewer, 163 with 12
		c := newCounter()
		c.count.MaxFirstNameLen = counts
		_, issues, err := validate(t, c, in, "")
		if err != nil || len(issues) != 0 {
			t.Errorf("err = %v, issues = %+v; want a valid proposal", err, issues)
		}
	})

	t.Run("an email subject too long for the email audience, though sms names are short", func(t *testing.T) {
		in := validInput()
		in["email_subject"] = strings.Repeat("s", 70) + "{{first_name}}" // 77 with 5 or fewer, 82 with 12
		c := newCounter()
		c.count.MaxFirstNameLen = counts
		_, issues, err := validate(t, c, in, "")
		if err != nil {
			t.Fatal(err)
		}
		if len(issues) != 1 || issues[0].Field != "email_subject" || issues[0].Code != content.CodeTooLongWorstCase {
			t.Fatalf("issues = %+v, want one too_long_worst_case on email_subject", issues)
		}
		const want = "email_subject is 82 characters for the longest first name in this audience (12 characters); the limit is 80"
		if issues[0].Message != want {
			t.Errorf("message = %q\nwant      %q", issues[0].Message, want)
		}
	})

	t.Run("sms only: email's longer names do not count", func(t *testing.T) {
		in := validInput()
		in["channels"] = []any{"sms"}
		in["sms_body"] = body
		in["email_subject"], in["email_body"] = "", ""
		c := newCounter()
		c.count.MaxFirstNameLen = crmclient.ChannelInts{SMS: 5, Email: 99}
		p, issues, err := validate(t, c, in, "")
		if err != nil || len(issues) != 0 {
			t.Fatalf("err = %v, issues = %+v", err, issues)
		}
		if diff := cmp.Diff(map[string]int{"sms_body": worstLen(body, 7)}, p.WorstCase); diff != "" {
			t.Errorf("WorstCase (-want +got):\n%s", diff)
		}
		if p.SMS == nil || p.SMS.Encoding != content.EncodingGSM7 || p.SMS.Units != worstLen(body, 7) {
			t.Errorf("SMS = %+v, want GSM-7 with %d units", p.SMS, worstLen(body, 7))
		}
		if diff := cmp.Diff([]string{"sms"}, p.Channels); diff != "" {
			t.Errorf("Channels (-want +got):\n%s", diff)
		}
		if p.EmailSubject != "" || p.EmailBody != "" {
			t.Errorf("the email copy of an sms-only proposal is not empty: %+v", p.Input)
		}
	})

	t.Run("email only: no sms analysis", func(t *testing.T) {
		in := validInput()
		in["channels"] = []any{"email"}
		in["sms_body"] = ""
		c := newCounter()
		c.count.MaxFirstNameLen = counts
		p, issues, err := validate(t, c, in, "")
		if err != nil || len(issues) != 0 {
			t.Fatalf("err = %v, issues = %+v", err, issues)
		}
		if p.SMS != nil {
			t.Errorf("SMS = %+v, want nil", p.SMS)
		}
		if _, ok := p.WorstCase["sms_body"]; ok {
			t.Errorf("WorstCase has sms_body: %v", p.WorstCase)
		}
		if p.WorstCase["email_subject"] != worstLen(field(validInput(), "email_subject"), 12) {
			t.Errorf("WorstCase = %v, want the subject sized with 12", p.WorstCase)
		}
	})
}

func TestValidateSMSOnlyNeverChecksTheEmailFields(t *testing.T) {
	in := validInput()
	in["channels"] = []any{"sms"}
	in["email_subject"], in["email_body"] = "", ""
	c := newCounter()
	c.count.Email = 0 // nobody on email: irrelevant to an sms-only proposal
	p, issues, err := validate(t, c, in, "")
	if err != nil || len(issues) != 0 {
		t.Fatalf("err = %v, issues = %+v; an sms-only proposal with empty email fields is valid", err, issues)
	}
	if diff := cmp.Diff([]string{"sms"}, p.Channels); diff != "" {
		t.Errorf("Channels (-want +got):\n%s", diff)
	}
}

func TestValidateNormalisesChannels(t *testing.T) {
	in := validInput()
	in["channels"] = []any{"email", "sms", "email"}
	p, issues, err := validate(t, newCounter(), in, "")
	if err != nil || len(issues) != 0 {
		t.Fatalf("err = %v, issues = %+v", err, issues)
	}
	if diff := cmp.Diff([]string{"sms", "email"}, p.Channels); diff != "" {
		t.Errorf("Channels (-want +got):\n%s", diff)
	}
}

func TestValidateCollectsEveryIssueInOneCall(t *testing.T) {
	t.Run("structure and rule", func(t *testing.T) {
		in := validInput()
		in["name"] = strings.Repeat("a", 81)
		in["language"] = "de"
		in["channels"] = []any{"sms"} // the email copy is still there
		in["tone"] = "friendly"
		in["rule"] = ruleJSON(obj{"type": "attribute", "field": "city", "op": "in", "values": []any{"Atlantis"}})
		c := newCounter()
		_, issues, err := validate(t, c, in, "")
		if err != nil {
			t.Fatal(err)
		}
		want := []string{
			"email_body copy_mismatch", "email_subject copy_mismatch", "language invalid", "name too_long",
			"rule.conditions[0].values[0] unknown_value", "tone unknown_field",
		}
		got := keys(issues)
		slices.Sort(got)
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("issues (-want +got):\n%s", diff)
		}
		if len(c.rules) != 0 {
			t.Error("counted an invalid rule")
		}
	})

	t.Run("structure and content", func(t *testing.T) {
		in := validInput()
		in["name"] = ""
		in["sms_body"] = strings.Repeat("a", 162) + "{{first_name}}"
		in["email_subject"] = "Merhaba {{last_name}}"
		in["email_body"] = ""
		c := newCounter()
		_, issues, err := validate(t, c, in, "")
		if err != nil {
			t.Fatal(err)
		}
		want := []string{"email_body copy_mismatch", "email_subject unknown_variable", "name required", "sms_body too_long"}
		got := keys(issues)
		slices.Sort(got)
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("issues (-want +got):\n%s", diff)
		}
		if len(c.rules) != 1 {
			t.Errorf("the rule was counted %d times, want once", len(c.rules))
		}
	})
}

func TestValidateInvalidJSONIsNotAnIssue(t *testing.T) {
	for _, in := range []string{
		``, `   `, `not json`, `{"name":"Fo`, `{"name":"x",}`, `[1,2]`, `"text"`, `42`, `null`, `true`, `{"name":"x"`,
	} {
		t.Run(in, func(t *testing.T) {
			c := newCounter()
			p, issues, err := validate(t, c, []byte(in), exampleBrief)
			var invalid *proposal.ErrInvalidJSON
			if !errors.As(err, &invalid) {
				t.Fatalf("err = %v (%T), want *ErrInvalidJSON", err, err)
			}
			if invalid.Err == nil || err.Error() == "" || !errors.Is(err, invalid.Err) {
				t.Errorf("ErrInvalidJSON = %+v: want a cause that Error and Unwrap report", invalid)
			}
			if len(issues) != 0 || len(c.rules) != 0 || len(p.Channels) != 0 {
				t.Errorf("issues = %+v, counted %d, proposal %+v; want nothing", issues, len(c.rules), p)
			}
		})
	}
}

func TestValidateCounterErrors(t *testing.T) {
	t.Run("crm unavailable fails the run, with no issues", func(t *testing.T) {
		c := newCounter()
		c.err = &crmclient.UnavailableError{Status: 503}
		in := validInput()
		in["name"] = "" // an issue that must not be reported instead of the failure
		p, issues, err := validate(t, c, in, "")
		var ue *crmclient.UnavailableError
		if !errors.As(err, &ue) || ue.Status != 503 {
			t.Fatalf("err = %v, want the *UnavailableError", err)
		}
		if len(issues) != 0 {
			t.Errorf("issues = %+v, want none: the run fails", issues)
		}
		if p.Name != "" {
			t.Errorf("proposal = %+v, want zero", p)
		}
	})

	t.Run("a rule the crm rejects becomes issues", func(t *testing.T) {
		c := newCounter()
		c.err = &crmclient.InvalidRuleError{Errors: []segment.FieldError{
			{Path: "conditions[1].days", Code: segment.CodeOutOfRange, Message: "days must be between 1 and 365, got 400"},
		}}
		_, issues, err := validate(t, c, validInput(), "")
		if err != nil {
			t.Fatalf("err = %v, want issues for Claude", err)
		}
		want := []proposal.Issue{{Field: "rule.conditions[1].days", Code: segment.CodeOutOfRange, Message: "days must be between 1 and 365, got 400"}}
		if diff := cmp.Diff(want, issues); diff != "" {
			t.Errorf("issues (-want +got):\n%s", diff)
		}
	})

	t.Run("any other failure is returned, not blamed on Claude", func(t *testing.T) {
		c := newCounter()
		c.err = &crmclient.RequestError{Status: 401, Code: "unauthorized", Detail: "bad token", Fields: []httpx.FieldError{}}
		_, issues, err := validate(t, c, validInput(), "")
		var re *crmclient.RequestError
		if !errors.As(err, &re) || len(issues) != 0 {
			t.Errorf("err = %v, issues = %+v; want the RequestError and no issues", err, issues)
		}
	})

	t.Run("a cancelled context is returned", func(t *testing.T) {
		c := newCounter()
		c.err = context.Canceled
		_, issues, err := validate(t, c, validInput(), "")
		if !errors.Is(err, context.Canceled) || len(issues) != 0 {
			t.Errorf("err = %v, issues = %+v", err, issues)
		}
	})
}

func TestValidateWarnings(t *testing.T) {
	// Plain ASCII copy, so that sms_ucs2 stays out of these tests.
	asciiCopy := func(in obj) {
		in["sms_body"] = "Hi {{first_name}}, your cart is waiting."
		in["email_subject"] = "Your cart"
		in["email_body"] = "Hi {{first_name}}, come back."
	}

	t.Run("brief city missing from the rule", func(t *testing.T) {
		tests := []struct {
			name, brief string
			rule        any
			want        []string // cities named in the warning
		}{
			{"plain", "Ankara'daki müşterilere indirim gönder", cartOnly, []string{"Ankara"}},
			{"upper case, dotted capital I", "İZMİR'deki herkese", cartOnly, []string{"İzmir"}},
			{"ascii spelling of İstanbul", "Istanbul daki kullanıcılar", cartOnly, []string{"İstanbul"}},
			{"upper case ascii", "ISTANBUL", cartOnly, []string{"İstanbul"}},
			{"dotless ı written as i", "bartin'da yaşayanlar", cartOnly, []string{"Bartın"}},
			{"curly apostrophe", "Ankara’daki", cartOnly, []string{"Ankara"}},
			{"two cities", "Izmir ve Ankara için", cartOnly, []string{"Ankara", "İzmir"}},
			{"a suffix glued on is not the city", "Ankaralılara gönder", cartOnly, nil},
			{"inside another word", "Bankara", cartOnly, nil},
			{"no city in the brief", "sepetini unutanlara hatırlat", cartOnly, nil},
			{"empty brief", "", cartOnly, nil},
			{"the rule has the city", exampleBrief, validInput()["rule"], nil},
			{"the rule excludes the city", "İstanbul dışındakiler", ruleJSON(
				obj{"type": "attribute", "field": "city", "op": "not_in", "values": []any{"İstanbul"}},
			), nil},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				in := validInput()
				asciiCopy(in)
				in["rule"] = tc.rule
				p, issues, err := validate(t, newCounter(), in, tc.brief)
				if err != nil || len(issues) != 0 {
					t.Fatalf("err = %v, issues = %+v", err, issues)
				}
				var got []proposal.Warning
				for _, w := range p.Warnings {
					if w.Code == "brief_city_not_in_rule" {
						got = append(got, w)
					}
				}
				if len(tc.want) == 0 {
					if len(got) != 0 {
						t.Errorf("unexpected warning: %+v", got)
					}
					return
				}
				if len(got) != 1 {
					t.Fatalf("got %d brief_city_not_in_rule warnings, want 1: %+v", len(got), p.Warnings)
				}
				for _, city := range tc.want {
					if !strings.Contains(got[0].Message, city) {
						t.Errorf("message %q does not name %s", got[0].Message, city)
					}
				}
			})
		}
	})

	t.Run("a free-text city attribute has nothing to match", func(t *testing.T) {
		in := validInput()
		asciiCopy(in)
		in["rule"] = cartOnly
		raw := encode(t, in)
		p, _, err := proposal.Validate(context.Background(), raw, segment.DefaultCatalog(nil), newCounter(), "Ankara")
		if err != nil || len(p.Warnings) != 0 {
			t.Errorf("err = %v, warnings = %+v; want none", err, p.Warnings)
		}
	})

	t.Run("tiny audience", func(t *testing.T) {
		tests := []struct {
			name     string
			sms, em  int
			channels []any
			want     bool
		}{
			{"both under ten", 4, 7, []any{"sms", "email"}, true},
			{"one channel reaches plenty", 3, 50, []any{"sms", "email"}, false},
			{"exactly ten", 10, 10, []any{"sms", "email"}, false},
			{"nine", 9, 9, []any{"sms", "email"}, true},
			{"sms only, nine", 9, 500, []any{"sms"}, true},
			{"sms only, the other channel is big", 20, 3, []any{"sms"}, false},
			{"email only, three", 500, 3, []any{"email"}, true},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				in := validInput()
				asciiCopy(in)
				in["channels"] = tc.channels
				if len(tc.channels) == 1 {
					if tc.channels[0] == "sms" {
						in["email_subject"], in["email_body"] = "", ""
					} else {
						in["sms_body"] = ""
					}
				}
				c := newCounter()
				c.count.Total, c.count.SMS, c.count.Email = 1000, tc.sms, tc.em
				p, issues, err := validate(t, c, in, "")
				if err != nil || len(issues) != 0 {
					t.Fatalf("err = %v, issues = %+v", err, issues)
				}
				got := slices.Contains(codes(p.Warnings), "tiny_audience")
				if got != tc.want {
					t.Errorf("tiny_audience = %v, want %v (warnings %+v)", got, tc.want, p.Warnings)
				}
			})
		}
	})

	t.Run("sms ucs-2", func(t *testing.T) {
		in := validInput()
		asciiCopy(in)
		p, _, _ := validate(t, newCounter(), in, "")
		if len(p.Warnings) != 0 || p.SMS == nil || p.SMS.Encoding != content.EncodingGSM7 {
			t.Errorf("GSM-7 copy: warnings = %+v, SMS = %+v; want none and GSM-7", p.Warnings, p.SMS)
		}

		in["sms_body"] = "Merhaba {{first_name}}, sepetin seni bekliyor, kaçırma"
		p, _, _ = validate(t, newCounter(), in, "")
		if diff := cmp.Diff([]string{"sms_ucs2"}, codes(p.Warnings)); diff != "" {
			t.Errorf("warnings (-want +got):\n%s", diff)
		}
		if len(p.Warnings) == 1 && !strings.Contains(p.Warnings[0].Message, "ı") {
			t.Errorf("message %q does not name the characters that forced UCS-2", p.Warnings[0].Message)
		}
	})

	t.Run("an email-only proposal with Turkish copy has no sms warning", func(t *testing.T) {
		in := validInput()
		in["channels"] = []any{"email"}
		in["sms_body"] = ""
		p, _, _ := validate(t, newCounter(), in, "")
		if len(p.Warnings) != 0 {
			t.Errorf("warnings = %+v, want none", p.Warnings)
		}
	})

	t.Run("all three, in a stable order", func(t *testing.T) {
		in := validInput()
		in["rule"] = cartOnly
		c := newCounter()
		c.count.SMS, c.count.Email = 3, 4
		p, issues, err := validate(t, c, in, "Ankara'daki müşteriler")
		if err != nil || len(issues) != 0 {
			t.Fatalf("err = %v, issues = %+v", err, issues)
		}
		want := []string{"brief_city_not_in_rule", "tiny_audience", "sms_ucs2"}
		if diff := cmp.Diff(want, codes(p.Warnings)); diff != "" {
			t.Errorf("warnings (-want +got):\n%s", diff)
		}
	})
}

// A GSM-7 text sent to people whose names have ç, ğ, ı, İ or ş goes out as
// UCS-2 for them, at 70 characters per part, so the worst-case SMS the marketer
// is shown (and the parts they are billed) must be that. The characters, which
// the limit counts, do not change.
func TestValidateSizesTheSMSForNamesOutsideGSM7(t *testing.T) {
	// 141 characters and a 9-letter name: 150 characters, 1 part in GSM-7, 3 in UCS-2.
	body := strings.Repeat("a", 141) + "{{first_name}}"
	tests := []struct {
		name         string
		nonGSM       *crmclient.ChannelInts
		wantEncoding content.Encoding
		wantParts    int
		wantNote     string
	}{
		{"none have such a name", &crmclient.ChannelInts{SMS: 0, Email: 12}, content.EncodingGSM7, 1, ""},
		{"some have", &crmclient.ChannelInts{SMS: 41, Email: 0}, content.EncodingUCS2, 3, "41 of the people reached by SMS"},
		{"only the email people have", &crmclient.ChannelInts{SMS: 0, Email: 41}, content.EncodingGSM7, 1, ""},
		{"unknown is assumed to be the worst, and the warning says so", nil, content.EncodingUCS2, 3, "assum"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			in := validInput()
			in["sms_body"] = body
			c := newCounter()
			c.count.NonGSMNames = tc.nonGSM

			p, issues, err := validate(t, c, in, "")

			if err != nil || len(issues) != 0 {
				t.Fatalf("err = %v, issues = %+v", err, issues)
			}
			if p.SMS == nil || p.SMS.Encoding != tc.wantEncoding || p.SMS.Parts != tc.wantParts || p.SMS.Units != 150 {
				t.Errorf("SMS = %+v, want %s, 150 units, %d part(s)", p.SMS, tc.wantEncoding, tc.wantParts)
			}
			if p.WorstCase["sms_body"] != 150 {
				t.Errorf("WorstCase[sms_body] = %d, want 150: the encoding must not change the character count", p.WorstCase["sms_body"])
			}
			if tc.wantNote == "" {
				if len(p.Warnings) != 0 {
					t.Errorf("warnings = %+v, want none", p.Warnings)
				}
				return
			}
			if diff := cmp.Diff([]string{"sms_ucs2"}, codes(p.Warnings)); diff != "" {
				t.Fatalf("warnings (-want +got):\n%s", diff)
			}
			if msg := p.Warnings[0].Message; !strings.Contains(msg, tc.wantNote) || strings.Contains(msg, "characters outside GSM-7 (") {
				t.Errorf("warning = %q, want it to say %q and not blame a letter of the text", msg, tc.wantNote)
			}
			if len(p.SMS.NonGSM) != 0 {
				t.Errorf("SMS.NonGSM = %q, want none: no character of the text forces UCS-2", p.SMS.NonGSM)
			}
		})
	}
}

// Past the limit even with no name, the message states the worst case, the one
// number the issue and the counters share (T17: one measure).
func TestValidateTooLongMessageStatesTheWorstCase(t *testing.T) {
	in := validInput()
	in["sms_body"] = strings.Repeat("a", 197) + "{{first_name}}" // 204 with the fallback, 206 for 9 letters

	_, issues, err := validate(t, newCounter(), in, "")

	if err != nil || len(issues) != 1 || issues[0].Code != content.CodeTooLong {
		t.Fatalf("err = %v, issues = %+v; want one too_long", err, issues)
	}
	const want = "sms_body is 206 characters for the longest first name in this audience (9 characters); the limit is 160"
	if issues[0].Message != want {
		t.Errorf("message = %q\nwant      %q", issues[0].Message, want)
	}
}
