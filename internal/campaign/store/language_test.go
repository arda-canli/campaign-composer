package store_test

import (
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
)

var altEN = &domain.AltCopy{Language: "en", SMSBody: "Hi {{first_name}}", EmailSubject: "Subject", EmailBody: "Body"}

func TestLanguage_AnExistingCampaignReadsAsUnknown(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	if c.Language != "" || c.AltCopy != nil {
		t.Errorf("Language = %q, AltCopy = %+v; want unknown and none", c.Language, c.AltCopy)
	}
}

func TestUpdateDraft_StoresTheLanguageAndTheAlternateCopyAndClearsThem(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)

	got, err := e.store.UpdateDraft(t.Context(), c.ID, c.Version, domain.Draft{Name: "n", SMSBody: "s", Language: "tr", AltCopy: altEN})
	if err != nil {
		t.Fatal(err)
	}
	if got.Language != "tr" {
		t.Errorf("Language = %q, want tr", got.Language)
	}
	stored, err := e.store.GetCampaign(t.Context(), c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(altEN, stored.AltCopy); diff != "" {
		t.Errorf("stored AltCopy (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(got, stored); diff != "" {
		t.Errorf("returned differs from stored:\n%s", diff)
	}

	// A draft is replaced as a whole: a nil alternate clears the stored one.
	cleared, err := e.store.UpdateDraft(t.Context(), c.ID, got.Version, domain.Draft{Name: "n", SMSBody: "s", Language: "tr"})
	if err != nil {
		t.Fatal(err)
	}
	if cleared.AltCopy != nil {
		t.Errorf("AltCopy = %+v after writing none, want nil", cleared.AltCopy)
	}
	var isNull bool
	if err := e.pool.QueryRow(t.Context(), `SELECT alt_copy IS NULL FROM campaigns WHERE id = $1`, c.ID).Scan(&isNull); err != nil || !isNull {
		t.Errorf("alt_copy is SQL NULL = %v (err %v), want true: JSON null would not be NULL", isNull, err)
	}
}

func TestUpdateDraft_RefusesALanguageOutsideTrEn(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	if _, err := e.store.UpdateDraft(t.Context(), c.ID, c.Version, domain.Draft{Name: "n", Language: "de"}); err == nil {
		t.Error("language de was stored, want the CHECK to refuse it")
	}
}

func TestFinishComposeRun_WritesTheLanguageAndTheAlternateCopy(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	run := e.acquire(t, c.ID)
	f := finish(c, run)
	f.Draft.Language, f.Draft.AltCopy = "tr", altEN

	if _, err := e.store.FinishComposeRun(t.Context(), f); err != nil {
		t.Fatalf("FinishComposeRun: %v", err)
	}

	got, err := e.store.GetCampaign(t.Context(), c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Language != "tr" {
		t.Errorf("Language = %q, want tr", got.Language)
	}
	if diff := cmp.Diff(altEN, got.AltCopy); diff != "" {
		t.Errorf("AltCopy (-want +got):\n%s", diff)
	}
}

func TestAudience_LanguagesRoundTripAndUnknownStaysNil(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	a := sampleAudience()
	a.Languages = []domain.LanguageCount{{Language: "tr", Total: 90, SMS: 70, Email: 60}, {Language: "en", Total: 30, SMS: 10, Email: 40}}
	got, err := e.store.UpdateDraft(t.Context(), c.ID, c.Version, domain.Draft{Name: "n", Audience: a})
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(a.Languages, got.Audience.Languages); diff != "" {
		t.Errorf("Languages (-want +got):\n%s", diff)
	}

	// An audience stored before the field existed has no "languages" key.
	if _, err := e.pool.Exec(t.Context(), `UPDATE campaigns SET audience = audience - 'languages' WHERE id = $1`, c.ID); err != nil {
		t.Fatal(err)
	}
	old, err := e.store.GetCampaign(t.Context(), c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if old.Audience == nil || old.Audience.Languages != nil {
		t.Errorf("Languages = %v, want nil (unknown)", old.Audience)
	}
}
