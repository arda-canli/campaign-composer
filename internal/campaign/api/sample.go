package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/content"
	"github.com/arda-canli/campaign-composer/internal/crmclient"
	"github.com/arda-canli/campaign-composer/internal/platform/httpx"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

const (
	defaultSampleLimit = 5
	// maxSampleLimit is the CRM's own bound on one sample.
	maxSampleLimit = 10
)

// sampleCustomerView is one person of the sample as the browser sees them: the
// CRM's masked values, passed through. There is no id (the browser has no use
// for a handle on a person) and no event dates.
type sampleCustomerView struct {
	FirstName    string  `json:"first_name"`
	LastInitial  string  `json:"last_initial"`
	City         string  `json:"city"`
	District     *string `json:"district"`
	SMSConsent   bool    `json:"sms_consent"`
	EmailConsent bool    `json:"email_consent"`
	Email        string  `json:"email"`
	Phone        string  `json:"phone"`
	// Language is the person's language, null when the CRM has none.
	Language *string `json:"language"`
	// Rendered is the copy of each of the campaign's channels as this person
	// would be sent it (D-024), keyed "sms" and "email".
	Rendered map[domain.Channel]renderedChannelView `json:"rendered"`
}

// renderedChannelView is one channel's preview for one person, and the
// language of the copy it was rendered from.
type renderedChannelView struct {
	CopyLanguage *string `json:"copy_language"`
	renderedView
}

type sampleView struct {
	// RuleVersion is the campaign version the sample was drawn for. The people
	// do not depend on it (see API.sampleSeed); the screen compares it with the
	// campaign's version to tell a fresh sample from a stale one.
	RuleVersion int                  `json:"rule_version"`
	Customers   []sampleCustomerView `json:"customers"`
}

func (a *API) newSampleCustomerView(camp domain.Campaign, c crmclient.Customer) sampleCustomerView {
	v := sampleCustomerView{
		FirstName: c.FirstName, LastInitial: c.LastInitial, City: c.City, District: textPtr(c.District),
		SMSConsent: c.SMSConsent, EmailConsent: c.EmailConsent, Email: c.Email, Phone: c.Phone,
		Language: textPtr(c.Language), Rendered: map[domain.Channel]renderedChannelView{},
	}
	for _, ch := range domain.EnabledChannels(camp.SMSBody, camp.EmailSubject, camp.EmailBody) {
		m := domain.Message{Channel: ch, Language: c.Language, Vars: map[string]string{content.VarFirstName: c.FirstName}}
		v.Rendered[ch] = renderedChannelView{
			CopyLanguage: textPtr(domain.CopyFor(camp, c.Language, ch).Language),
			renderedView: a.render(camp, m),
		}
	}
	return v
}

// sample shows a few of the people the campaign's stored rule reaches, so the
// review screen can preview the copy with real names. The CRM draws them and
// masks their addresses; this only forwards. The seed is the campaign's id and
// its rule: the same people on every reload and every copy-only save, and
// different ones once the audience changes.
func (a *API) sample(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		notFound(w, r, "campaign")
		return
	}
	var fe fieldErrors
	limit := pageLimit(r.URL.Query(), "limit", defaultSampleLimit, maxSampleLimit, &fe)
	if fe.reject(w, r) {
		return
	}
	c, err := a.store.GetCampaign(r.Context(), id)
	if err != nil {
		a.storeFailure(w, r, "sample", "campaign", err)
		return
	}
	if c.Rule == nil || len(c.Rule.Conditions) == 0 {
		problem(w, r, http.StatusConflict, CodeConflict, "this campaign has no audience yet: write a brief or add a condition first")
		return
	}
	if a.sampler == nil {
		problem(w, r, http.StatusServiceUnavailable, CodeUnavailable, "the audience service could not answer; try again in a moment")
		return
	}

	got, err := a.sampler.Sample(r.Context(), *c.Rule, limit, a.sampleSeed(c))
	if err != nil {
		a.crmUnavailable(w, r, "sample", err)
		return
	}
	view := sampleView{RuleVersion: c.Version, Customers: make([]sampleCustomerView, len(got))}
	for i, cust := range got {
		view.Customers[i] = a.newSampleCustomerView(c, cust)
	}
	httpx.WriteJSON(w, http.StatusOK, view)
}

// sampleSeed is the CRM's seed for a campaign's preview people: the campaign's
// id and a hash of its normalised rule. The version is left out on purpose:
// every save bumps it, and a marketer typing the copy would watch the people
// change under the preview with each save. Two spellings of one audience
// ("istanbul" and "İstanbul") normalise to the same rule and so hash the same.
// A stored rule the catalog no longer accepts is hashed as it is, so the seed
// still holds still while the marketer fixes it.
func (a *API) sampleSeed(c domain.Campaign) string {
	r := *c.Rule
	if norm, errs := segment.Validate(r, a.catalog()); len(errs) == 0 {
		r = norm
	}
	encoded, _ := json.Marshal(r) // a Rule is plain strings and numbers: it always encodes
	sum := sha256.Sum256(encoded)
	// Eight bytes are plenty to tell two audiences apart, and keep the seed
	// well inside the CRM's 200 bytes.
	return c.ID.String() + ":" + hex.EncodeToString(sum[:8])
}
