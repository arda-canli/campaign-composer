package measure

import (
	"slices"
	"testing"
)

func TestReconcile(t *testing.T) {
	app := []AppMessage{
		{Key: "a", State: "delivered"},
		{Key: "b", State: "undelivered"},
		{Key: "c", State: "accepted"},
		{Key: "d", State: "skipped", Code: "consent_revoked"},
		{Key: "e", State: "failed", Code: "provider_unavailable"},
		{Key: "f", State: "failed", Code: "too_many_tries"},
		{Key: "g", State: "delivered"},
	}
	rows := []ProviderRow{
		{Key: "a"}, {Key: "b"}, {Key: "c"},
		{Key: "d"}, // sent, then the app skipped on retry: the ack-lost edge
		{Key: "e"}, // sent, the app gave up
		{Key: "zzz"},
		// g: the app says delivered, the provider has nothing
	}
	r := Reconcile(app, rows)
	if r.Matched != 3 {
		t.Errorf("Matched = %d, want 3 (a, b, c)", r.Matched)
	}
	if !slices.Equal(r.Orphans, []string{"zzz"}) {
		t.Errorf("Orphans = %v, want [zzz]", r.Orphans)
	}
	if !slices.Equal(r.Phantoms, []string{"g"}) {
		t.Errorf("Phantoms = %v, want [g]", r.Phantoms)
	}
	if r.RowButNotSent["skipped/consent_revoked"] != 1 || r.RowButNotSent["failed/provider_unavailable"] != 1 || len(r.RowButNotSent) != 2 {
		t.Errorf("RowButNotSent = %v, want skipped/consent_revoked 1 and failed/provider_unavailable 1", r.RowButNotSent)
	}
	if r.OK() {
		t.Error("OK() = true with an orphan and a phantom")
	}
}

func TestReconcile_CleanRun(t *testing.T) {
	app := []AppMessage{{Key: "a", State: "delivered"}, {Key: "b", State: "accepted"}, {Key: "c", State: "skipped", Code: "consent_revoked"}}
	rows := []ProviderRow{{Key: "a"}, {Key: "b"}}
	r := Reconcile(app, rows)
	if !r.OK() || r.Matched != 2 || len(r.Orphans)+len(r.Phantoms) != 0 || len(r.RowButNotSent) != 0 {
		t.Errorf("Reconcile = %+v, want a clean match of 2", r)
	}
}

func TestReconcile_OneRowIsNotEnoughToCallItAMatchWhenTheKeyRepeats(t *testing.T) {
	// Two provider rows for one recipient are a duplicate (S2), and are
	// reported as such rather than matched twice.
	r := Reconcile([]AppMessage{{Key: "a", State: "delivered"}}, []ProviderRow{{Key: "a"}, {Key: "a"}})
	if !slices.Equal(r.Duplicates, []string{"a"}) || r.OK() {
		t.Errorf("Duplicates = %v, OK = %v; want [a] and not OK", r.Duplicates, r.OK())
	}
}

func TestReconcile_NothingAtAllIsNotAPass(t *testing.T) {
	// The wrong campaign id returns no rows; every message is then a phantom.
	app := []AppMessage{{Key: "a", State: "delivered"}, {Key: "b", State: "delivered"}}
	r := Reconcile(app, nil)
	if r.OK() || len(r.Phantoms) != 2 {
		t.Errorf("Reconcile(app, no rows) = %+v, want 2 phantoms and not OK", r)
	}
	if Reconcile(nil, nil).OK() {
		t.Error("Reconcile(nil, nil).OK() = true: an empty comparison proves nothing")
	}
}

func TestReconcile_APhantomAloneFails(t *testing.T) {
	// Everything else matches; one message the app calls delivered has no
	// provider row. That alone must fail the comparison.
	app := []AppMessage{{Key: "a", State: "delivered"}, {Key: "b", State: "delivered"}}
	r := Reconcile(app, []ProviderRow{{Key: "a"}})
	if r.OK() || !slices.Equal(r.Phantoms, []string{"b"}) || len(r.Orphans) != 0 || len(r.Duplicates) != 0 {
		t.Errorf("Reconcile = %+v, want only the phantom b and not OK", r)
	}
}
