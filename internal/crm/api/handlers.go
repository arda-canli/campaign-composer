package api

import (
	"cmp"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/arda-canli/campaign-composer/internal/crm/contract"
	"github.com/arda-canli/campaign-composer/internal/crm/store"
	"github.com/arda-canli/campaign-composer/internal/platform/httpx"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

// observe runs one database call and records its duration and outcome under
// op. It wraps only calls that reach the store: a request rejected earlier is
// not a query.
func observe[T any](a *API, op string, fn func() (T, error)) (T, error) {
	start := a.clock.Now()
	v, err := fn()
	a.metrics.query(op, err, a.clock.Now().Sub(start))
	return v, err
}

func (a *API) schema(w http.ResponseWriter, _ *http.Request) {
	s := a.snap.Load()
	httpx.WriteJSON(w, http.StatusOK, contract.Schema{
		Catalog: s.catalog, ToolSchema: s.toolSchema, Today: a.today(), Customers: s.customers,
	})
}

func (a *API) count(w http.ResponseWriter, r *http.Request) {
	var req contract.RuleRequest
	if !decodeBody(w, r, &req) {
		return
	}
	cat := a.snap.Load().catalog
	rule, ok := validRule(w, r, req.Rule, cat)
	if !ok {
		return
	}

	now := a.clock.Now()
	res, err := observe(a, "count", func() (store.AudienceCount, error) { return a.store.Count(r.Context(), rule, now) })
	if err != nil {
		a.fail(w, r, "count", err)
		return
	}
	languages := make([]contract.LanguageCount, 0, len(res.Languages))
	for _, l := range res.Languages {
		languages = append(languages, contract.LanguageCount{Language: l.Language, Total: l.Total, SMS: l.SMS, Email: l.Email})
	}
	httpx.WriteJSON(w, http.StatusOK, contract.Count{
		Rule:            rule,
		Description:     segment.Describe(rule, cat),
		Total:           res.Total,
		SMS:             res.SMS,
		Email:           res.Email,
		Both:            res.Both,
		MaxFirstNameLen: contract.ChannelInts{SMS: res.MaxFirstNameLen.SMS, Email: res.MaxFirstNameLen.Email},
		NonGSMNames:     &contract.ChannelInts{SMS: res.NonGSMNames.SMS, Email: res.NonGSMNames.Email},
		Languages:       languages,
	})
}

func (a *API) sample(w http.ResponseWriter, r *http.Request) {
	var req contract.SampleRequest
	if !decodeBody(w, r, &req) {
		return
	}
	var fe fieldErrors
	fe.checkLimit(req.Limit, contract.MaxSampleLimit)
	if fe.reject(w, r) {
		return
	}
	rule, ok := validRule(w, r, req.Rule, a.snap.Load().catalog)
	if !ok {
		return
	}

	now := a.clock.Now()
	got, err := observe(a, "sample", func() ([]store.SampleCustomer, error) {
		return a.store.Sample(r.Context(), rule, now, req.Limit, req.Seed)
	})
	if err != nil {
		a.fail(w, r, "sample", err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, contract.Customers{Customers: customers(got)})
}

func (a *API) findCustomers(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	query := strings.TrimSpace(q.Get("query"))
	limit := contract.MaxFindLimit

	var fe fieldErrors
	switch n := utf8.RuneCountInString(query); {
	case n == 0:
		fe.add("query", contract.FieldRequired, "query is required: a name, an exact email address or a phone number")
	case n < contract.MinQueryRunes:
		fe.add("query", contract.FieldTooShort, "query must have at least %d characters", contract.MinQueryRunes)
	case n > contract.MaxQueryRunes:
		fe.add("query", contract.FieldTooLong, "query must have at most %d characters", contract.MaxQueryRunes)
	}
	if raw := q.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil {
			fe.add("limit", contract.FieldInvalid, "limit must be a whole number")
		} else {
			limit = n
			fe.checkLimit(limit, contract.MaxFindLimit)
		}
	}
	if fe.reject(w, r) {
		return
	}

	got, err := observe(a, "find", func() ([]store.SampleCustomer, error) {
		return a.store.FindCustomers(r.Context(), query, limit)
	})
	if err != nil {
		a.fail(w, r, "find", err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, contract.Customers{Customers: customers(got)})
}

func (a *API) export(w http.ResponseWriter, r *http.Request) {
	var req contract.ExportRequest
	if !decodeBody(w, r, &req) {
		return
	}
	var fe fieldErrors
	fe.checkChannel(req.Channel)
	fe.checkLimit(req.Limit, contract.MaxExportLimit)
	if fe.reject(w, r) {
		return
	}
	rule, ok := validRule(w, r, req.Rule, a.snap.Load().catalog)
	if !ok {
		return
	}
	after := uuid.Nil
	if req.After != nil {
		after = *req.After
	}

	now := a.clock.Now()
	got, err := observe(a, "export", func() ([]store.Recipient, error) {
		return a.store.Export(r.Context(), rule, now, req.Channel, after, req.Limit)
	})
	if err != nil {
		a.fail(w, r, "export", err)
		return
	}

	page := contract.ExportPage{Recipients: make([]contract.Recipient, 0, len(got))}
	for _, rc := range got {
		page.Recipients = append(page.Recipients, contract.Recipient{ID: rc.ID, FirstName: rc.FirstName, Address: rc.Address, Language: rc.Language})
	}
	// A full page may be the last one; the caller finds out from the empty
	// page that follows. Asking the store for one extra row would avoid that
	// call but break at the maximum page size, which the store caps.
	if len(got) == req.Limit {
		next := got[len(got)-1].ID
		page.Next = &next
	}
	httpx.WriteJSON(w, http.StatusOK, page)
}

func (a *API) checkConsents(w http.ResponseWriter, r *http.Request) {
	var req contract.ConsentCheckRequest
	if !decodeBody(w, r, &req) {
		return
	}
	var fe fieldErrors
	fe.checkChannel(req.Channel)
	if len(req.CustomerIDs) > contract.MaxConsentIDs {
		fe.add("customer_ids", contract.FieldTooMany, "at most %d customer ids per call, got %d", contract.MaxConsentIDs, len(req.CustomerIDs))
	}
	if fe.reject(w, r) {
		return
	}

	got, err := observe(a, "consent_check", func() ([]uuid.UUID, error) {
		return a.store.ConsentedIDs(r.Context(), req.Channel, req.CustomerIDs)
	})
	if err != nil {
		a.fail(w, r, "consent_check", err)
		return
	}
	if got == nil {
		got = []uuid.UUID{} // [] on the wire, not null
	}
	httpx.WriteJSON(w, http.StatusOK, contract.ConsentCheckResponse{Consented: got})
}

func (a *API) updateConsents(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		var fe fieldErrors
		fe.add("id", contract.FieldInvalid, "id must be a customer uuid")
		fe.reject(w, r)
		return
	}
	var req contract.ConsentPatch
	if !decodeBody(w, r, &req) {
		return
	}
	if req.SMS == nil && req.Email == nil {
		var fe fieldErrors
		fe.add("body", contract.FieldRequired, "set sms, email or both")
		fe.reject(w, r)
		return
	}

	now := a.clock.Now()
	state, err := observe(a, "consent_update", func() (contract.ConsentState, error) {
		return a.applyConsents(r, id, req, now)
	})
	if err != nil {
		a.fail(w, r, "consent_update", err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, state)
}

// applyConsents writes the requested changes and reads the result back. Each
// channel is its own transaction in the store, so the changes are not atomic;
// withdrawals go first, so that a failure half-way leaves the customer
// opted out rather than opted in (A2: when in doubt, do not message).
func (a *API) applyConsents(r *http.Request, id uuid.UUID, req contract.ConsentPatch, now time.Time) (contract.ConsentState, error) {
	type change struct {
		channel string
		granted bool
	}
	var changes []change
	if req.SMS != nil {
		changes = append(changes, change{contract.ChannelSMS, *req.SMS})
	}
	if req.Email != nil {
		changes = append(changes, change{contract.ChannelEmail, *req.Email})
	}
	slices.SortStableFunc(changes, func(x, y change) int { return cmp.Compare(btoi(x.granted), btoi(y.granted)) })

	ctx := r.Context()
	for _, c := range changes {
		if err := a.store.SetConsent(ctx, id, c.channel, c.granted, consentSource, now); err != nil {
			return contract.ConsentState{}, err
		}
	}

	granted := func(channel string) (bool, error) {
		ids, err := a.store.ConsentedIDs(ctx, channel, []uuid.UUID{id})
		return len(ids) > 0, err
	}
	var state contract.ConsentState
	var err error
	if state.SMS, err = granted(contract.ChannelSMS); err != nil {
		return contract.ConsentState{}, err
	}
	if state.Email, err = granted(contract.ChannelEmail); err != nil {
		return contract.ConsentState{}, err
	}
	return state, nil
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// customers maps the store's masked customers to the wire form, as an empty
// slice (not null) when there are none.
func customers(in []store.SampleCustomer) []contract.Customer {
	out := make([]contract.Customer, 0, len(in))
	for _, c := range in {
		out = append(out, contract.Customer{
			ID: c.ID, FirstName: c.FirstName, LastInitial: c.LastInitial, City: c.City, District: c.District,
			Email: c.Email, Phone: c.Phone, SMSConsent: c.SMSConsent, EmailConsent: c.EmailConsent, Language: c.Language,
			LastCartAdd: utc(c.LastCartAdd), LastPurchase: utc(c.LastPurchase),
		})
	}
	return out
}

// utc gives timestamps one zone on the wire, whatever the database
// connection's is.
func utc(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}
