package content_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/arda-canli/campaign-composer/internal/content"
)

// okDraft returns a valid draft; tests override the field under examination.
func okDraft() content.Draft {
	return content.Draft{
		SMSBody:      "Selam {{first_name}}, %30 indirim seni bekliyor.",
		EmailSubject: "{{first_name}}, sepetin seni bekliyor",
		EmailBody:    "Merhaba {{first_name}},\n\nSepetindeki ürünler için %30 indirim hazır.",
	}
}

func validate(d content.Draft, worst content.MaxLens) []content.Issue {
	return content.Validate(d, content.DefaultVars(), content.DefaultLimits(), worst)
}

func TestDefaultLimits(t *testing.T) {
	if got, want := content.DefaultLimits(), (content.Limits{SMSBody: 160, EmailSubject: 80, EmailBody: 5000}); got != want {
		t.Fatalf("DefaultLimits() = %+v, want %+v", got, want)
	}
}

func TestValidateAcceptsAGoodDraft(t *testing.T) {
	if issues := validate(okDraft(), content.MaxLens{"first_name": 14}); len(issues) != 0 {
		t.Fatalf("issues = %+v, want none", issues)
	}
}

func TestValidateEmpty(t *testing.T) {
	tests := []struct {
		field string
		set   func(*content.Draft)
	}{
		{"sms_body", func(d *content.Draft) { d.SMSBody = "" }},
		{"email_subject", func(d *content.Draft) { d.EmailSubject = "" }},
		{"email_body", func(d *content.Draft) { d.EmailBody = "" }},
		{"sms_body", func(d *content.Draft) { d.SMSBody = " \n\t " }},
	}
	for _, tc := range tests {
		d := okDraft()
		tc.set(&d)
		issues := validate(d, nil)
		if len(issues) != 1 || issues[0].Field != tc.field || issues[0].Code != "empty" {
			t.Errorf("field %s: issues = %+v, want one empty issue", tc.field, issues)
		}
	}
}

func TestValidateSMSLength(t *testing.T) {
	tests := []struct {
		name  string
		runes int
		want  bool // too long?
	}{
		{"exactly 160 passes", 160, false},
		{"161 is too long", 161, true},
		{"159 passes", 159, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			d := okDraft()
			d.SMSBody = strings.Repeat("a", tc.runes)
			issues := validate(d, nil)
			if !tc.want {
				if len(issues) != 0 {
					t.Fatalf("issues = %+v, want none", issues)
				}
				return
			}
			if len(issues) != 1 {
				t.Fatalf("issues = %+v, want one", issues)
			}
			got := issues[0]
			if got.Field != "sms_body" || got.Code != "too_long" || got.Limit != 160 || got.Actual != tc.runes {
				t.Fatalf("issue = %+v, want sms_body too_long limit=160 actual=%d", got, tc.runes)
			}
		})
	}
}

func TestValidateSubjectAndBodyLength(t *testing.T) {
	d := okDraft()
	d.EmailSubject = strings.Repeat("s", 80)
	d.EmailBody = strings.Repeat("b", 5000)
	if issues := validate(d, nil); len(issues) != 0 {
		t.Fatalf("at the limits: issues = %+v, want none", issues)
	}

	d.EmailSubject = strings.Repeat("s", 81)
	d.EmailBody = strings.Repeat("b", 5001)
	issues := validate(d, nil)
	if len(issues) != 2 {
		t.Fatalf("issues = %+v, want two", issues)
	}
	if issues[0].Field != "email_subject" || issues[0].Code != "too_long" || issues[0].Limit != 80 || issues[0].Actual != 81 {
		t.Errorf("subject issue = %+v", issues[0])
	}
	if issues[1].Field != "email_body" || issues[1].Code != "too_long" || issues[1].Limit != 5000 || issues[1].Actual != 5001 {
		t.Errorf("body issue = %+v", issues[1])
	}
}

func TestValidateCountsRunesAfterNFC(t *testing.T) {
	d := okDraft()
	// 160 characters, each written decomposed: 320 code points before NFC.
	d.SMSBody = strings.Repeat("ü", 160)
	if issues := validate(d, nil); len(issues) != 0 {
		t.Fatalf("160 decomposed characters: issues = %+v, want none", issues)
	}
	d.SMSBody = strings.Repeat("ü", 161)
	issues := validate(d, nil)
	if len(issues) != 1 || issues[0].Code != "too_long" || issues[0].Actual != 161 {
		t.Fatalf("161 decomposed characters: issues = %+v, want too_long actual=161", issues)
	}
}

func TestValidateLengthIncludesFallbackForVariables(t *testing.T) {
	d := okDraft()
	// 154 literals + fallback "Merhaba" (7) = 161.
	d.SMSBody = strings.Repeat("a", 154) + "{{first_name}}"
	issues := validate(d, nil)
	if len(issues) != 1 || issues[0].Code != "too_long" || issues[0].Actual != 161 {
		t.Fatalf("issues = %+v, want one too_long with actual=161", issues)
	}
}

func TestValidateWorstCase(t *testing.T) {
	d := okDraft()
	d.SMSBody = strings.Repeat("a", 150) + "{{first_name}}" // 157 with the fallback

	t.Run("longest real name does not fit", func(t *testing.T) {
		issues := validate(d, content.MaxLens{"first_name": 14})
		if len(issues) != 1 {
			t.Fatalf("issues = %+v, want one", issues)
		}
		got := issues[0]
		if got.Field != "sms_body" || got.Code != "too_long_worst_case" || got.Limit != 160 || got.Actual != 164 {
			t.Fatalf("issue = %+v, want sms_body too_long_worst_case limit=160 actual=164", got)
		}
	})
	t.Run("longest real name fits exactly", func(t *testing.T) {
		if issues := validate(d, content.MaxLens{"first_name": 10}); len(issues) != 0 {
			t.Fatalf("issues = %+v, want none", issues)
		}
	})
	t.Run("a name shorter than the fallback still reserves the fallback", func(t *testing.T) {
		d := okDraft()
		d.SMSBody = strings.Repeat("a", 154) + "{{first_name}}" // 154 + max(3, 7) = 161
		issues := validate(d, content.MaxLens{"first_name": 3})
		// Rendering with fallbacks is already 161, so it is plain too_long and
		// the worst-case check does not pile a second issue on top.
		if len(issues) != 1 || issues[0].Code != "too_long" {
			t.Fatalf("issues = %+v, want one too_long", issues)
		}
	})
	t.Run("no MaxLens means no worst-case check", func(t *testing.T) {
		if issues := validate(d, nil); len(issues) != 0 {
			t.Fatalf("issues = %+v, want none", issues)
		}
	})
	t.Run("variable absent from MaxLens is assumed to be as long as the catalog allows", func(t *testing.T) {
		issues := validate(d, content.MaxLens{})
		if len(issues) != 1 || issues[0].Code != "too_long_worst_case" || issues[0].Actual != 200 {
			t.Fatalf("issues = %+v, want one too_long_worst_case with actual=200 (150 + catalog max 50)", issues)
		}
	})
	t.Run("repeated variable counts every occurrence", func(t *testing.T) {
		d := okDraft()
		d.SMSBody = strings.Repeat("a", 140) + "{{first_name}} {{first_name}}"
		// 140 + 1 (space) + 2*10 = 161 > 160, while with fallbacks: 140+1+14 = 155.
		issues := validate(d, content.MaxLens{"first_name": 10})
		if len(issues) != 1 || issues[0].Code != "too_long_worst_case" || issues[0].Actual != 161 {
			t.Fatalf("issues = %+v, want one too_long_worst_case with actual=161", issues)
		}
	})
	t.Run("applies to the subject too", func(t *testing.T) {
		d := okDraft()
		d.EmailSubject = strings.Repeat("s", 70) + "{{first_name}}" // 84 > 80 with 14
		issues := validate(d, content.MaxLens{"first_name": 14})
		if len(issues) != 1 || issues[0].Field != "email_subject" || issues[0].Code != "too_long_worst_case" || issues[0].Limit != 80 || issues[0].Actual != 84 {
			t.Fatalf("issues = %+v, want one email_subject too_long_worst_case actual=84", issues)
		}
	})
}

// One measure: a field that is over the limit says how long it is for the
// recipient it is longest for, the number the counters on the screen show, not
// the shorter number it happens to have with the fallback name.
func TestValidateReportsTheLargerLengthWhenBothAreOver(t *testing.T) {
	d := okDraft()
	d.SMSBody = strings.Repeat("a", 197) + "{{first_name}}" // 204 with the fallback "Merhaba", 206 for a 9-letter name

	issues := validate(d, content.MaxLens{"first_name": 9})

	if len(issues) != 1 {
		t.Fatalf("issues = %+v, want one", issues)
	}
	got := issues[0]
	if got.Actual != 206 || got.Limit != 160 {
		t.Errorf("actual, limit = %d, %d; want 206, 160: the worst case, not the fallback's 204", got.Actual, got.Limit)
	}
	// Over the limit even with no name, so it is still the plain too_long.
	if got.Code != "too_long" {
		t.Errorf("code = %q, want too_long", got.Code)
	}
	if !strings.Contains(got.Message, "could reach 206 characters") || strings.Contains(got.Message, "204") {
		t.Errorf("message = %q, want the worst-case wording with 206 and no 204", got.Message)
	}
}

// With no worst case to consult, the fallback's length is the only one there is.
func TestValidateReportsTheFallbackLengthWhenThereIsNoWorstCase(t *testing.T) {
	d := okDraft()
	d.SMSBody = strings.Repeat("a", 197) + "{{first_name}}"

	issues := validate(d, nil)

	if len(issues) != 1 || issues[0].Code != "too_long" || issues[0].Actual != 204 {
		t.Fatalf("issues = %+v, want one too_long with actual 204", issues)
	}
	if want := "sms body is 204 characters, over the limit of 160"; issues[0].Message != want {
		t.Errorf("message = %q, want %q", issues[0].Message, want)
	}
}

// A template with no variable is as long for everyone: the plain wording, not
// "could reach".
func TestValidateUsesThePlainWordingWhenTheWorstCaseIsNotLonger(t *testing.T) {
	d := okDraft()
	d.SMSBody = strings.Repeat("a", 161)

	issues := validate(d, content.MaxLens{"first_name": 12})

	if len(issues) != 1 || issues[0].Code != "too_long" || issues[0].Actual != 161 {
		t.Fatalf("issues = %+v, want one too_long with actual 161", issues)
	}
	if want := "sms body is 161 characters, over the limit of 160"; issues[0].Message != want {
		t.Errorf("message = %q, want %q", issues[0].Message, want)
	}
}

func TestValidateTemplateIssuesCarryTheField(t *testing.T) {
	d := okDraft()
	d.EmailSubject = "Hey {{last_name}}"
	issues := validate(d, nil)
	if len(issues) != 1 {
		t.Fatalf("issues = %+v, want one", issues)
	}
	got := issues[0]
	if got.Field != "email_subject" || got.Code != "unknown_variable" || got.Offset != 4 {
		t.Fatalf("issue = %+v, want email_subject unknown_variable at 4", got)
	}
}

func TestValidateSkipsLengthCheckWhenTemplateIsBroken(t *testing.T) {
	d := okDraft()
	d.SMSBody = "{{bogus}}" + strings.Repeat("a", 300)
	issues := validate(d, content.MaxLens{"first_name": 14})
	if len(issues) != 1 || issues[0].Code != "unknown_variable" {
		t.Fatalf("issues = %+v, want only unknown_variable", issues)
	}
}

func TestValidateReturnsEveryIssueOrderedByFieldThenOffset(t *testing.T) {
	d := content.Draft{
		SMSBody:      "{{a}} {{first_name}} {{b}}", // two unknown variables
		EmailSubject: strings.Repeat("s", 81),      // too long
		EmailBody:    "",                           // empty
	}
	issues := validate(d, nil)
	type key struct {
		field, code string
		offset      int
	}
	var got []key
	for _, is := range issues {
		got = append(got, key{is.Field, is.Code, is.Offset})
	}
	want := []key{
		{"sms_body", "unknown_variable", 0},
		{"sms_body", "unknown_variable", runeOffset(t, d.SMSBody, "{{b}}")},
		{"email_subject", "too_long", 0},
		{"email_body", "empty", 0},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("issues = %+v\nwant %+v", got, want)
	}
	for _, is := range issues {
		if is.Message == "" {
			t.Errorf("issue %+v has no message", is)
		}
	}
}

func TestValidateUsesTheGivenCatalogAndLimits(t *testing.T) {
	vars := map[string]content.Var{"city": {Name: "city", Fallback: "şehrin", MaxLen: 20}}
	lim := content.Limits{SMSBody: 20, EmailSubject: 10, EmailBody: 30}
	d := content.Draft{
		SMSBody:      "{{city}} için kampanya",
		EmailSubject: "{{first_name}}",
		EmailBody:    "kısa",
	}
	issues := content.Validate(d, vars, lim, content.MaxLens{"city": 12})
	var codes []string
	for _, is := range issues {
		codes = append(codes, is.Field+":"+is.Code)
	}
	want := []string{"sms_body:too_long_worst_case", "email_subject:unknown_variable"}
	if !reflect.DeepEqual(codes, want) {
		t.Fatalf("issues = %v, want %v", codes, want)
	}
}

func TestValidateZeroLimitsFailClosed(t *testing.T) {
	issues := content.Validate(okDraft(), content.DefaultVars(), content.Limits{}, nil)
	if len(issues) != 3 {
		t.Fatalf("issues = %+v, want three too_long (zero Limits is not 'unlimited')", issues)
	}
}

func TestIssueAndDraftJSONShape(t *testing.T) {
	b, err := json.Marshal(content.Issue{Field: "sms_body", Code: "too_long", Message: "m", Offset: 1, Limit: 160, Actual: 161})
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"field":"sms_body","code":"too_long","message":"m","offset":1,"limit":160,"actual":161}`
	if string(b) != want {
		t.Fatalf("Issue json = %s, want %s", b, want)
	}

	var d content.Draft
	if err := json.Unmarshal([]byte(`{"sms_body":"a","email_subject":"b","email_body":"c"}`), &d); err != nil {
		t.Fatal(err)
	}
	if d != (content.Draft{SMSBody: "a", EmailSubject: "b", EmailBody: "c"}) {
		t.Fatalf("Draft = %+v", d)
	}
}
