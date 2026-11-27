package api

import (
	"log/slog"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"golang.org/x/text/unicode/norm"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/platform/httpx"
)

const (
	maxBriefRunes = 1000
	// nameRunes is how much of the brief names a new campaign.
	nameRunes = 60
	// maxNameRunes bounds a name the marketer chose.
	maxNameRunes = 120

	defaultCampaignLimit = 20
	maxCampaignLimit     = 50
)

type createRequest struct {
	Brief string `json:"brief"`
}

// create makes a draft campaign from a brief. The brief is stored exactly as
// written; only the name is derived from it.
func (a *API) create(w http.ResponseWriter, r *http.Request) {
	var req createRequest
	if !decodeBody(w, r, &req) {
		return
	}
	var fe fieldErrors
	switch n := utf8.RuneCountInString(req.Brief); {
	case strings.TrimSpace(req.Brief) == "":
		fe.add("brief", fieldRequired, "write what the campaign should do")
	case n > maxBriefRunes:
		fe.add("brief", fieldTooLong, "the brief must be at most %d characters, got %d", maxBriefRunes, n)
	case hasNUL(req.Brief):
		fe.add("brief", fieldInvalid, "the brief must not contain NUL characters")
	}
	if fe.reject(w, r) {
		return
	}

	id, err := uuid.NewV7()
	if err != nil {
		a.log.ErrorContext(r.Context(), "request failed", slog.String("op", "create"), slog.Any("error", err))
		problem(w, r, http.StatusInternalServerError, CodeInternal, "something went wrong on our side; try again")
		return
	}
	if err := a.store.CreateCampaign(r.Context(), domain.Campaign{ID: id, Name: derivedName(req.Brief), Brief: req.Brief}); err != nil {
		a.storeFailure(w, r, "create", "campaign", err)
		return
	}
	// Read back, not assembled: the store stamps the timestamps and the
	// version, and the response must say what is stored.
	c, err := a.store.GetCampaign(r.Context(), id)
	if err != nil {
		a.storeFailure(w, r, "create", "campaign", err)
		return
	}
	a.log.InfoContext(r.Context(), "campaign created", slog.String("campaign_id", id.String()))
	w.Header().Set("Location", "/v1/campaigns/"+id.String())
	httpx.WriteJSON(w, http.StatusCreated, newCampaignView(c, domain.NewCounts(), a.clock.Now()))
}

// derivedName is the first 60 characters of the brief, with whitespace
// collapsed so a line break in the brief cannot end up in a title, and an
// ellipsis when the brief goes on. Characters are counted after NFC, so a
// letter written as a base and a combining mark is one.
func derivedName(brief string) string {
	text := strings.Join(strings.Fields(norm.NFC.String(brief)), " ")
	runes := []rune(text)
	if len(runes) <= nameRunes {
		return text
	}
	return strings.TrimRight(string(runes[:nameRunes]), " ") + "…"
}

// hasNUL reports whether s contains U+0000, which Postgres cannot store in
// text; refusing it here turns what would be a server error into a field error.
func hasNUL(s string) bool { return strings.ContainsRune(s, 0) }

// parseID reads a canonical UUID path value. The standard parser also accepts
// braced, URN and unhyphenated spellings; our ids are always the 36-character
// form, so anything else is not one of ours.
func parseID(s string) (uuid.UUID, bool) {
	id, err := uuid.Parse(s)
	if err != nil || len(s) != 36 {
		return uuid.UUID{}, false
	}
	return id, true
}

// list pages through campaigns, newest first, with each one's message totals.
func (a *API) list(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var fe fieldErrors
	limit := pageLimit(q, "limit", defaultCampaignLimit, maxCampaignLimit, &fe)
	before := pageCursor(q, &fe)
	if fe.reject(w, r) {
		return
	}

	// One more than the page, to know whether there is a next page without a
	// count query and without ever handing out an empty last page.
	rows, err := a.store.ListCampaigns(r.Context(), limit+1, before)
	if err != nil {
		a.storeFailure(w, r, "list", "campaign", err)
		return
	}
	var next *uuid.UUID
	if len(rows) > limit {
		rows = rows[:limit]
		next = &rows[limit-1].ID
	}

	ids := make([]uuid.UUID, len(rows))
	for i, row := range rows {
		ids[i] = row.ID
	}
	totals, err := a.store.TotalsForCampaigns(r.Context(), ids)
	if err != nil {
		a.storeFailure(w, r, "list", "campaign", err)
		return
	}
	now := a.clock.Now()
	out := campaignList{Campaigns: make([]summaryView, len(rows)), Next: next}
	for i, row := range rows {
		out.Campaigns[i] = newSummaryView(row, totals[row.ID], now)
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

// get returns one campaign with its live counts.
func (a *API) get(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		notFound(w, r, "campaign")
		return
	}
	c, err := a.store.GetCampaign(r.Context(), id)
	if err != nil {
		a.storeFailure(w, r, "get", "campaign", err)
		return
	}
	counts, err := a.store.CountsByState(r.Context(), id)
	if err != nil {
		a.storeFailure(w, r, "get", "campaign", err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, newCampaignView(c, counts, a.clock.Now()))
}
