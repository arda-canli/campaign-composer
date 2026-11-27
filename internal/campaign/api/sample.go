package api

import (
	"net/http"
	"strconv"

	"github.com/arda-canli/campaign-composer/internal/crmclient"
	"github.com/arda-canli/campaign-composer/internal/platform/httpx"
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
}

type sampleView struct {
	// RuleVersion is the campaign version the sample was drawn for, which is
	// also what its seed is made of.
	RuleVersion int                  `json:"rule_version"`
	Customers   []sampleCustomerView `json:"customers"`
}

func newSampleCustomerView(c crmclient.Customer) sampleCustomerView {
	return sampleCustomerView{
		FirstName: c.FirstName, LastInitial: c.LastInitial, City: c.City, District: textPtr(c.District),
		SMSConsent: c.SMSConsent, EmailConsent: c.EmailConsent, Email: c.Email, Phone: c.Phone,
	}
}

// sample shows a few of the people the campaign's stored rule reaches, so the
// review screen can preview the copy with real names. The CRM draws them and
// masks their addresses; this only forwards. The seed is the campaign's id and
// version: the same people on every reload, and different ones once the rule
// changes.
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

	got, err := a.sampler.Sample(r.Context(), *c.Rule, limit, c.ID.String()+":"+strconv.Itoa(c.Version))
	if err != nil {
		a.crmUnavailable(w, r, "sample", err)
		return
	}
	view := sampleView{RuleVersion: c.Version, Customers: make([]sampleCustomerView, len(got))}
	for i, cust := range got {
		view.Customers[i] = newSampleCustomerView(cust)
	}
	httpx.WriteJSON(w, http.StatusOK, view)
}
