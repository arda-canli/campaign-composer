package store

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/arda-canli/campaign-composer/internal/content"
	"github.com/arda-canli/campaign-composer/internal/crm/crmtest"
)

// The count of names with a letter outside GSM-7 must say what the SMS
// analysis will say, or the worst case it feeds would be wrong again. This
// asks the database and AnalyzeSMS the same question about every name of a
// large table and compares the answers one by one.
//
// The table is generated, not typed: every character of the alphabet (all
// GSM-7), every code point of the first 12,288 (Latin, Greek, Cyrillic, the
// punctuation and symbol blocks, kana), the fullwidth forms, a range of emoji
// beyond the BMP, and every Latin letter followed by every combining mark, whose
// NFC form is a precomposed letter in some cases (u + diaeresis is ü, GSM-7;
// s + cedilla is ş, not) and nothing in others.
func TestNonGSMNamePredicate_AgreesWithAnalyzeSMSOnEveryCharacter(t *testing.T) {
	names := nameTable()
	pool := crmtest.NewPool(t)

	rows, err := pool.Query(t.Context(), `
		SELECT n.i, `+nonGSMName("n.name", "$2::text")+`
		  FROM unnest($1::text[]) WITH ORDINALITY AS n(name, i)`, names, nonGSMPattern())
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	defer rows.Close()

	seen, nonGSM, disagreements := 0, 0, 0
	for rows.Next() {
		var i int
		var sql bool
		if err := rows.Scan(&i, &sql); err != nil {
			t.Fatal(err)
		}
		name := names[i-1]
		want := content.AnalyzeSMS(name).Encoding == content.EncodingUCS2
		seen++
		if want {
			nonGSM++
		}
		if sql != want {
			if disagreements++; disagreements <= 20 {
				t.Errorf("%q (%U): the database says non-GSM = %v, AnalyzeSMS says %v", name, []rune(name), sql, want)
			}
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if seen != len(names) {
		t.Fatalf("the database answered for %d of %d names", seen, len(names))
	}
	// A table that is all one answer would make the comparison worthless: the
	// alphabet alone gives 137 GSM-7 names.
	if gsm := seen - nonGSM; gsm < len([]rune(content.GSMChars())) || nonGSM < 10_000 {
		t.Errorf("%d GSM-7 and %d non-GSM names: the table does not exercise both answers", gsm, nonGSM)
	}
	if disagreements > 20 {
		t.Errorf("... and %d more disagreements", disagreements-20)
	}
}

// nameTable returns the names the predicate is checked on: one character each,
// or a base letter with a combining mark.
func nameTable() []string {
	var names []string
	add := func(r rune) {
		// Surrogates are not characters, and Postgres text cannot hold NUL.
		if r == 0 || (r >= 0xD800 && r <= 0xDFFF) || !utf8.ValidRune(r) {
			return
		}
		names = append(names, string(r))
	}
	for _, r := range content.GSMChars() {
		add(r)
	}
	for r := rune(1); r < 0x3000; r++ {
		add(r)
	}
	for r := rune(0xFF00); r < 0x10000; r++ {
		add(r)
	}
	for r := rune(0x1F300); r < 0x1F700; r++ {
		add(r)
	}
	letters := "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"
	for _, base := range letters {
		for mark := rune(0x300); mark < 0x370; mark++ {
			names = append(names, fmt.Sprintf("%c%c", base, mark))
		}
	}
	// Whole names, as a customer has them: the characters mix.
	names = append(names, "Ayşe", "Gül", "Çetin", "Gökhan", "Ümit", "İlker", "Ali€", "Seçil", "Ay\U0001F600", strings.Repeat("a", 50))
	return names
}
