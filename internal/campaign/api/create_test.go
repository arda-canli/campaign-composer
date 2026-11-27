package api_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
)

const turkishBrief = "Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki kullanıcılara %30 indirim hatırlatması gönder. Samimi ama kısa olsun."

// Row 1: a brief becomes a draft campaign, named after the brief.
func TestCreate_ReturnsTheDraftWithTheBriefStoredVerbatim(t *testing.T) {
	f := newFixture(t)
	// Leading and trailing whitespace and a newline are the marketer's own.
	brief := "  " + turkishBrief + "\nSMS ve e-posta.  "

	rec := f.do(http.MethodPost, "/v1/campaigns", map[string]string{"brief": brief})

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201; body: %s", rec.Code, rec.Body)
	}
	got := decode[campaignJSON](t, rec)
	if got.Brief != brief {
		t.Errorf("brief in the response = %q, want it verbatim", got.Brief)
	}
	id, err := uuid.Parse(got.ID)
	if err != nil || id.Version() != 7 {
		t.Errorf("id = %q (%v), want a UUIDv7", got.ID, err)
	}
	if got.Status != "draft" || got.Version != 1 {
		t.Errorf("status, version = %q, %d; want draft, 1", got.Status, got.Version)
	}
	if got.Rule != nil || got.Audience != nil || got.RuleDescription != "" {
		t.Errorf("a new campaign has no rule or audience yet, got rule %v, audience %v, description %q", got.Rule, got.Audience, got.RuleDescription)
	}
	if got.Channels == nil || len(got.Channels) != 0 {
		t.Errorf("channels = %#v, want an empty list (never null)", got.Channels)
	}
	if got.CreatedAt != rfc3339(epoch) || got.UpdatedAt != rfc3339(epoch) {
		t.Errorf("created_at, updated_at = %q, %q; want the clock's %q", got.CreatedAt, got.UpdatedAt, rfc3339(epoch))
	}
	if got.ApprovedBy != nil || got.ApprovedAt != nil || got.MaterializedAt != nil || got.CompletedAt != nil || got.FailureReason != nil {
		t.Errorf("a draft has no approval, materialisation, completion or failure: %+v", got)
	}
	if loc := rec.Header().Get("Location"); loc != "/v1/campaigns/"+got.ID {
		t.Errorf("Location = %q, want /v1/campaigns/%s", loc, got.ID)
	}
	if diff := cmp.Diff(campaignKeys, keysOf(t, rec.Body.Bytes())); diff != "" {
		t.Errorf("keys of a Campaign (-want +got):\n%s", diff)
	}

	stored := f.campaign(id)
	if stored.Brief != brief || stored.Name != got.Name || stored.Status != domain.StatusDraft {
		t.Errorf("stored campaign = {brief %q, name %q, status %s}, want the response's", stored.Brief, stored.Name, stored.Status)
	}
}

func TestCreate_CountsAreZeroFilledForBothChannels(t *testing.T) {
	f := newFixture(t)

	got := decode[campaignJSON](t, f.do(http.MethodPost, "/v1/campaigns", map[string]string{"brief": "b"}))

	for _, ch := range []string{"sms", "email"} {
		if len(got.Counts[ch]) != len(stateNames) {
			t.Errorf("counts[%s] = %v, want all %d states", ch, got.Counts[ch], len(stateNames))
		}
		for _, s := range stateNames {
			if n, ok := got.Counts[ch][s]; !ok || n != 0 {
				t.Errorf("counts[%s][%s] = %d, present %v; want a zero", ch, s, n, ok)
			}
		}
	}
}

func TestCreate_NameIsTheFirst60RunesOfTheBriefTrimmedWithAnEllipsisWhenCut(t *testing.T) {
	sixty := strings.Repeat("ç", 60)
	tests := []struct {
		name, brief, want string
	}{
		{"a short brief is the name", "Sepet hatırlatması", "Sepet hatırlatması"},
		{"surrounding whitespace is trimmed", "  \n Sepet hatırlatması \t", "Sepet hatırlatması"},
		{"exactly 60 runes is not cut", sixty, sixty},
		{"one rune more is cut with an ellipsis", sixty + "ç", sixty + "…"},
		{"runes are counted, not bytes", strings.Repeat("İ", 100), strings.Repeat("İ", 60) + "…"},
		{"a cut that ends in a space drops the space", strings.Repeat("a", 59) + " bbbbb", strings.Repeat("a", 59) + "…"},
		{"line breaks inside become single spaces", "İstanbul\n\nsepet\thatırlatması", "İstanbul sepet hatırlatması"},
		{"the example brief of the case", turkishBrief, "Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanb…"},
	}
	f := newFixture(t)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := f.do(http.MethodPost, "/v1/campaigns", map[string]string{"brief": tt.brief})

			if rec.Code != http.StatusCreated {
				t.Fatalf("status = %d, want 201; body: %s", rec.Code, rec.Body)
			}
			if got := decode[campaignJSON](t, rec).Name; got != tt.want {
				t.Errorf("name = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestCreate_RefusesABriefOutsideOneToAThousandRunes(t *testing.T) {
	tests := []struct {
		name, body, wantCode string
	}{
		{"empty", `{"brief":""}`, "required"},
		{"whitespace only", `{"brief":" \n\t "}`, "required"},
		{"missing", `{}`, "required"},
		{"1001 runes", `{"brief":"` + strings.Repeat("ş", 1001) + `"}`, "too_long"},
		{"a NUL character", `{"brief":"a\u0000b"}`, "invalid"},
	}
	f := newFixture(t)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f.spy.reset()

			p := wantProblem(t, f.do(http.MethodPost, "/v1/campaigns", tt.body), http.StatusUnprocessableEntity, "invalid_request")

			if len(p.Errors) != 1 || p.Errors[0].Field != "brief" || p.Errors[0].Code != tt.wantCode {
				t.Errorf("errors = %+v, want one error on brief with code %q", p.Errors, tt.wantCode)
			}
			if n := f.spy.count("CreateCampaign"); n != 0 {
				t.Errorf("CreateCampaign was called %d times for a refused brief", n)
			}
		})
	}
}

func TestCreate_AcceptsABriefOfExactlyAThousandRunes(t *testing.T) {
	f := newFixture(t)
	brief := strings.Repeat("ş", 1000)

	rec := f.do(http.MethodPost, "/v1/campaigns", map[string]string{"brief": brief})

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201; body: %s", rec.Code, rec.Body)
	}
	if got := decode[campaignJSON](t, rec).Brief; got != brief {
		t.Errorf("a 1000-rune brief was changed: %d runes back", len([]rune(got)))
	}
}

func TestCreate_RefusesMalformedRequests(t *testing.T) {
	f := newFixture(t)
	tests := []struct {
		name string
		body any
		mod  func(*http.Request)
		want int
	}{
		{"an unknown field", `{"brief":"b","name":"x"}`, nil, http.StatusBadRequest},
		{"not JSON", `{"brief":`, nil, http.StatusBadRequest},
		{"a brief that is not text", `{"brief":7}`, nil, http.StatusBadRequest},
		{"another content type", `{"brief":"b"}`, func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") }, http.StatusUnsupportedMediaType},
		{"a huge body", `{"brief":"` + strings.Repeat("a", 200<<10) + `"}`, nil, http.StatusRequestEntityTooLarge},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var mods []func(*http.Request)
			if tt.mod != nil {
				mods = append(mods, tt.mod)
			}

			rec := f.do(http.MethodPost, "/v1/campaigns", tt.body, mods...)

			wantProblem(t, rec, tt.want, "invalid_request")
		})
	}
}
