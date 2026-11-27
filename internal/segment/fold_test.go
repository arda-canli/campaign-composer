package segment_test

import (
	"testing"

	"github.com/arda-canli/campaign-composer/internal/segment"
)

// FoldKey is the one folding the validator and every caller that matches
// Turkish text against the catalog share, so a spelling the validator would
// accept is also one a warning would recognise.
func TestFoldKey(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"dotted capital İ", "İSTANBUL", "istanbul"},
		{"ASCII capital I", "ISTANBUL", "istanbul"},
		{"dotless ı", "ıstanbul", "istanbul"},
		{"I + combining dot above", "İstanbul", "istanbul"},
		{"mixed", "İzMİR", "izmir"},
		{"ş stays apart from s, ı folds to i", "Şanlıurfa", "şanliurfa"},
		{"ç ğ ö ü fold by case only", "ÇĞÖÜ", "çğöü"},
		{"empty", "", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := segment.FoldKey(tc.in); got != tc.want {
				t.Errorf("FoldKey(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestFoldKeyMakesSpellingsOfACityEqual(t *testing.T) {
	for _, in := range []string{"İstanbul", "istanbul", "ISTANBUL", "Istanbul", "ıstanbul", "İstanbul"} {
		if got := segment.FoldKey(in); got != segment.FoldKey("İstanbul") {
			t.Errorf("FoldKey(%q) = %q, want the key of İstanbul", in, got)
		}
	}
	if segment.FoldKey("sanliurfa") == segment.FoldKey("Şanlıurfa") {
		t.Error("ş and s must stay distinct")
	}
}
