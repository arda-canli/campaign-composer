package content_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"golang.org/x/text/unicode/norm"

	"github.com/arda-canli/campaign-composer/internal/content"
)

// gsmBasic lists the code points of the GSM 03.38 default alphabet, written
// out position by position from the spec (0x1B is the escape and is
// deliberately absent). It is a second, independent copy of the table that
// the production code encodes as a string.
var gsmBasic = []rune{
	0x40, 0xA3, 0x24, 0xA5, 0xE8, 0xE9, 0xF9, 0xEC, 0xF2, 0xC7, 0x0A, 0xD8, 0xF8, 0x0D, 0xC5, 0xE5, // 0x00-0x0F
	0x394, 0x5F, 0x3A6, 0x393, 0x39B, 0x3A9, 0x3A0, 0x3A8, 0x3A3, 0x398, 0x39E /* ESC */, 0xC6, 0xE6, 0xDF, 0xC9, // 0x10-0x1F
	0x20, 0x21, 0x22, 0x23, 0xA4, 0x25, 0x26, 0x27, 0x28, 0x29, 0x2A, 0x2B, 0x2C, 0x2D, 0x2E, 0x2F, // 0x20-0x2F
	0x30, 0x31, 0x32, 0x33, 0x34, 0x35, 0x36, 0x37, 0x38, 0x39, 0x3A, 0x3B, 0x3C, 0x3D, 0x3E, 0x3F, // 0x30-0x3F
	0xA1, 0x41, 0x42, 0x43, 0x44, 0x45, 0x46, 0x47, 0x48, 0x49, 0x4A, 0x4B, 0x4C, 0x4D, 0x4E, 0x4F, // 0x40-0x4F
	0x50, 0x51, 0x52, 0x53, 0x54, 0x55, 0x56, 0x57, 0x58, 0x59, 0x5A, 0xC4, 0xD6, 0xD1, 0xDC, 0xA7, // 0x50-0x5F
	0xBF, 0x61, 0x62, 0x63, 0x64, 0x65, 0x66, 0x67, 0x68, 0x69, 0x6A, 0x6B, 0x6C, 0x6D, 0x6E, 0x6F, // 0x60-0x6F
	0x70, 0x71, 0x72, 0x73, 0x74, 0x75, 0x76, 0x77, 0x78, 0x79, 0x7A, 0xE4, 0xF6, 0xF1, 0xFC, 0xE0, // 0x70-0x7F
}

// gsmExtension is the escape table: each of these costs two septets.
var gsmExtension = []rune{'^', '{', '}', '\\', '[', '~', ']', '|', '€', '\f'}

const caseSMS = "Selam Elif, sepetindeki ürünler seni bekliyor! Bugüne özel %30 indirim kodun: SEPET30. Kaçırma, gece yarısı bitiyor."

func TestGSMBasicTableHasAllPositions(t *testing.T) {
	if len(gsmBasic) != 127 {
		t.Fatalf("test table has %d entries, want 127 (128 positions minus ESC)", len(gsmBasic))
	}
}

func TestAnalyzeSMSEveryGSMBasicCharIsOneSeptet(t *testing.T) {
	for _, r := range gsmBasic {
		got := content.AnalyzeSMS(string(r))
		if got.Encoding != "GSM-7" || got.Units != 1 || len(got.NonGSM) != 0 {
			t.Errorf("%U: got %+v, want GSM-7 with 1 unit", r, got)
		}
	}
}

func TestAnalyzeSMSEveryExtensionCharIsTwoSeptets(t *testing.T) {
	for _, r := range gsmExtension {
		got := content.AnalyzeSMS(string(r))
		if got.Encoding != "GSM-7" || got.Units != 2 || len(got.NonGSM) != 0 {
			t.Errorf("%U: got %+v, want GSM-7 with 2 units", r, got)
		}
	}
}

func TestAnalyzeSMSEverythingElseForcesUCS2(t *testing.T) {
	in := make(map[rune]bool)
	for _, r := range gsmBasic {
		in[r] = true
	}
	for _, r := range gsmExtension {
		in[r] = true
	}
	// Sweep Latin, Greek, Cyrillic and punctuation blocks. Runes that NFC
	// rewrites (e.g. U+0340) are skipped: AnalyzeSMS judges the normalised
	// text, and those cases are covered separately.
	for r := rune(0); r < 0x800; r++ {
		s := string(r)
		if norm.NFC.String(s) != s || in[r] {
			continue
		}
		got := content.AnalyzeSMS(s)
		if got.Encoding != "UCS-2" || !reflect.DeepEqual(got.NonGSM, []string{s}) {
			t.Fatalf("%U: got %+v, want UCS-2 with NonGSM [%q]", r, got, s)
		}
	}
}

func TestAnalyzeSMSTurkishLetters(t *testing.T) {
	tests := []struct {
		char string
		gsm  bool
	}{
		{"ç", false}, // lowercase c-cedilla is NOT in the basic set...
		{"Ç", true},  // ...but the capital one is (0x09).
		{"ğ", false},
		{"Ğ", false},
		{"ı", false},
		{"İ", false},
		{"ş", false},
		{"Ş", false},
		// Turkish letters that do exist in GSM-7:
		{"ü", true},
		{"Ü", true},
		{"ö", true},
		{"Ö", true},
	}
	for _, tc := range tests {
		got := content.AnalyzeSMS("a" + tc.char + "b")
		wantEnc := content.Encoding("UCS-2")
		if tc.gsm {
			wantEnc = "GSM-7"
		}
		if got.Encoding != wantEnc {
			t.Errorf("%q: Encoding = %s, want %s", tc.char, got.Encoding, wantEnc)
		}
		if !tc.gsm && !reflect.DeepEqual(got.NonGSM, []string{tc.char}) {
			t.Errorf("%q: NonGSM = %q, want [%q]", tc.char, got.NonGSM, tc.char)
		}
	}
}

func TestAnalyzeSMSPartsAndCapacity(t *testing.T) {
	ascii := func(n int) string { return strings.Repeat("a", n) }
	ucs := func(n int) string { return strings.Repeat("ı", n) }
	tests := []struct {
		name                  string
		text                  string
		enc                   content.Encoding
		units, parts, perPart int
	}{
		{name: "ascii 160", text: ascii(160), enc: "GSM-7", units: 160, parts: 1, perPart: 160},
		{name: "ascii 161", text: ascii(161), enc: "GSM-7", units: 161, parts: 2, perPart: 153},
		{name: "ascii 306", text: ascii(306), enc: "GSM-7", units: 306, parts: 2, perPart: 153},
		{name: "ascii 307", text: ascii(307), enc: "GSM-7", units: 307, parts: 3, perPart: 153},
		{name: "159 ascii plus euro", text: ascii(159) + "€", enc: "GSM-7", units: 161, parts: 2, perPart: 153},
		{name: "158 ascii plus euro fits", text: ascii(158) + "€", enc: "GSM-7", units: 160, parts: 1, perPart: 160},
		{name: "empty has no parts", text: "", enc: "GSM-7", units: 0, parts: 0, perPart: 160},
		{name: "one dotless i", text: "ı", enc: "UCS-2", units: 1, parts: 1, perPart: 70},
		{name: "ucs2 70", text: ucs(70), enc: "UCS-2", units: 70, parts: 1, perPart: 70},
		{name: "ucs2 71", text: ucs(71), enc: "UCS-2", units: 71, parts: 2, perPart: 67},
		{name: "ucs2 134", text: ucs(134), enc: "UCS-2", units: 134, parts: 2, perPart: 67},
		{name: "ucs2 135", text: ucs(135), enc: "UCS-2", units: 135, parts: 3, perPart: 67},
		{name: "euro costs one unit in ucs2", text: "ı€", enc: "UCS-2", units: 2, parts: 1, perPart: 70},
		{name: "emoji is two utf-16 units", text: "😀", enc: "UCS-2", units: 2, parts: 1, perPart: 70},
		{name: "ascii plus emoji", text: "hi 😀", enc: "UCS-2", units: 5, parts: 1, perPart: 70},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := content.AnalyzeSMS(tc.text)
			if got.Encoding != tc.enc || got.Units != tc.units || got.Parts != tc.parts || got.PerPart != tc.perPart {
				t.Fatalf("got {%s units=%d parts=%d per_part=%d}, want {%s units=%d parts=%d per_part=%d}",
					got.Encoding, got.Units, got.Parts, got.PerPart, tc.enc, tc.units, tc.parts, tc.perPart)
			}
		})
	}
}

// A handset never splits an escape pair or a surrogate pair across parts: the
// pair that does not fit moves whole to the next part. So Parts is the greedy
// packing, not ceil(units / per-part). These are the cases where the two differ,
// each with a control that must not change.
func TestAnalyzeSMSPacksPartsLikeAHandset(t *testing.T) {
	a := func(n int) string { return strings.Repeat("a", n) }
	tests := []struct {
		name                  string
		text                  string
		units, parts, perPart int
	}{
		// 76 escape pairs fill 152 septets; the 77th cannot start in a 153-septet part.
		{name: "153 extension characters", text: strings.Repeat("{", 153), units: 306, parts: 3, perPart: 153},
		{name: "euro at the first boundary", text: a(152) + "€" + a(152), units: 306, parts: 3, perPart: 153},
		// 33 surrogate pairs fill 66 units of a 67-unit part.
		{name: "emoji at the first boundary", text: strings.Repeat("ş", 66) + "😀" + strings.Repeat("ş", 66), units: 134, parts: 3, perPart: 67},
		{name: "one hundred emoji", text: strings.Repeat("😀", 100), units: 200, parts: 4, perPart: 67},
		// Controls: the same shapes where the pair does fit, so ceil and greedy agree.
		{name: "escape pair exactly filling a part", text: a(151) + "{" + a(30), units: 183, parts: 2, perPart: 153},
		{name: "escape pair moved to the second part", text: a(152) + "{" + a(20), units: 174, parts: 2, perPart: 153},
		{name: "emoji exactly filling a part", text: strings.Repeat("ş", 65) + "😀" + strings.Repeat("ş", 10), units: 77, parts: 2, perPart: 67},
		{name: "two full GSM-7 parts", text: a(306), units: 306, parts: 2, perPart: 153},
		{name: "empty has no parts", text: "", units: 0, parts: 0, perPart: 160},
		// Up to the single-part limit nothing is split, whatever the characters are.
		{name: "escape pairs filling the single part", text: strings.Repeat("{", 80), units: 160, parts: 1, perPart: 160},
		{name: "emoji filling the single part", text: strings.Repeat("😀", 35), units: 70, parts: 1, perPart: 70},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := content.AnalyzeSMS(tc.text)
			if got.Units != tc.units || got.Parts != tc.parts || got.PerPart != tc.perPart {
				t.Fatalf("got units=%d parts=%d per_part=%d, want units=%d parts=%d per_part=%d",
					got.Units, got.Parts, got.PerPart, tc.units, tc.parts, tc.perPart)
			}
		})
	}
}

func TestAnalyzeSMSCaseExample(t *testing.T) {
	got := content.AnalyzeSMS(caseSMS)
	if got.Encoding != "UCS-2" || got.Units != 116 || got.Parts != 2 || got.PerPart != 67 {
		t.Fatalf("got %+v, want UCS-2, 116 units, 2 parts, 67 per part", got)
	}
	found := false
	for _, c := range got.NonGSM {
		if c == "ı" {
			found = true
		}
	}
	if !found {
		t.Fatalf("NonGSM = %q, want it to contain ı", got.NonGSM)
	}
}

func TestAnalyzeSMSNonGSMIsDistinctOrderedAndCapped(t *testing.T) {
	got := content.AnalyzeSMS("ışıçışç İ")
	want := []string{"ı", "ş", "ç", "İ"}
	if !reflect.DeepEqual(got.NonGSM, want) {
		t.Fatalf("NonGSM = %q, want %q (distinct, first-seen order)", got.NonGSM, want)
	}

	// 15 distinct Cyrillic letters: the list is capped at 10.
	got = content.AnalyzeSMS("абвгдежзийклмно")
	if len(got.NonGSM) != 10 {
		t.Fatalf("len(NonGSM) = %d, want 10", len(got.NonGSM))
	}
	if got.NonGSM[0] != "а" || got.NonGSM[9] != "й" {
		t.Fatalf("NonGSM = %q, want the first ten in order", got.NonGSM)
	}
}

func TestAnalyzeSMSNormalisesToNFC(t *testing.T) {
	tests := []struct {
		name                 string
		composed, decomposed string
		wantEnc              content.Encoding
		wantUnits            int
	}{
		{"u with diaeresis", "ü", "ü", "GSM-7", 1},
		{"e with acute", "é", "é", "GSM-7", 1},
		// Turkish capital I with dot: the canonical decomposition of U+0130
		// is I + U+0307. (Lowercase i + U+0307 has no precomposed form.)
		{"turkish capital dotted I", "İ", "İ", "UCS-2", 1},
		{"s with cedilla", "ş", "ş", "UCS-2", 1},
		{"angstrom sign", "Å", "Å", "GSM-7", 1},
		{"kelvin sign", "K", "K", "GSM-7", 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			a, b := content.AnalyzeSMS(tc.composed), content.AnalyzeSMS(tc.decomposed)
			if !reflect.DeepEqual(a, b) {
				t.Fatalf("composed %+v != decomposed %+v", a, b)
			}
			if a.Encoding != tc.wantEnc || a.Units != tc.wantUnits {
				t.Fatalf("got %+v, want %s with %d units", a, tc.wantEnc, tc.wantUnits)
			}
		})
	}
}

func TestAnalyzeSMSNonGSMIsNeverNilForJSON(t *testing.T) {
	b, err := json.Marshal(content.AnalyzeSMS("hi"))
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"encoding":"GSM-7","units":2,"parts":1,"per_part":160,"non_gsm":[]}`
	if string(b) != want {
		t.Fatalf("json = %s, want %s", b, want)
	}

	b, err = json.Marshal(content.AnalyzeSMS("ı"))
	if err != nil {
		t.Fatal(err)
	}
	const wantUCS = `{"encoding":"UCS-2","units":1,"parts":1,"per_part":70,"non_gsm":["ı"]}`
	if string(b) != wantUCS {
		t.Fatalf("json = %s, want %s", b, wantUCS)
	}
}
