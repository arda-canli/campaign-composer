package content_test

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"github.com/arda-canli/campaign-composer/internal/content"
)

// goldenPath is the file the browser's SMS counter is tested against
// (web/src/motion/gsm.golden.test.ts). It lives next to the TypeScript so a
// reader of either side finds the other's expectations.
const goldenPath = "../../web/src/motion/testdata/sms-golden.json"

// update rewrites the golden file. Run it for this package only:
//
//	go test ./internal/content -run TestSMSGolden -update
//
// (an unknown flag would fail the other packages of `go test ./...`).
var update = flag.Bool("update", false, "rewrite web/src/motion/testdata/sms-golden.json")

type goldenCase struct{ name, text string }

func rep(s string, n int) string { return strings.Repeat(s, n) }

// goldenCases is the fixed input table. The expected values are not written
// here: they come from AnalyzeSMS, so the file records what the server says and
// the TypeScript counter is held to it.
func goldenCases() []goldenCase {
	gallery := "Selam Elif, sepetindeki ürünler seni bekliyor! Bugüne özel %30 indirim kodun: SEPET30. Kaçırma, gece yarısı bitiyor."
	cases := []goldenCase{
		{"empty", ""},
		{"one space", " "},
		{"one GSM-7 letter", "a"},
		{"plain word", "Merhaba"},
		{"newline and carriage return", "a\nb\r\nc"},
		{"tab is not GSM-7", "a\tb"},
		{"the gallery SMS (ı ç force UCS-2)", gallery},
		{"the gallery SMS without the Turkish-only letters", "Selam Elif, sepetindeki ürünler seni bekliyor! Bugüne özel %30 indirim kodun: SEPET30. Kacirma, gece yarisi bitiyor."},
		{"the gallery SMS for the longest name", strings.Replace(gallery, "Elif", "Gülşahnur", 1)},
		{"the gallery SMS, NFD input", norm.NFD.String(gallery)},

		// Turkish letters, one at a time: only Ç ö ü Ö Ü are GSM-7.
		{"ç", "ç"}, {"Ç", "Ç"}, {"ğ", "ğ"}, {"Ğ", "Ğ"}, {"ı", "ı"}, {"İ", "İ"},
		{"ş", "ş"}, {"Ş", "Ş"}, {"ö", "ö"}, {"ü", "ü"}, {"Ö", "Ö"}, {"Ü", "Ü"},
		{"Turkish extras together", "çÇğĞıİöÖşŞüÜ"},

		// Other letters on the edge of GSM-7.
		{"GSM-7 accents é è ù ì ò à ñ Ñ", "éèùìòàñÑ"},
		{"GSM-7 symbols", "@£$¥¤§¿¡ÄÖÜ"},
		{"GSM-7 Greek capitals", "ΔΦΓΛΩΠΨΣΘΞ"},
		{"á is not GSM-7", "á"},
		{"lowercase alpha is not GSM-7", "α"},
		{"curly apostrophe is not GSM-7", "don’t"},
		{"non-breaking space is not GSM-7", "a b"},

		// The extension table: every character costs two septets.
		{"extension ^", "^"}, {"extension {", "{"}, {"extension }", "}"}, {"extension \\", "\\"},
		{"extension [", "["}, {"extension ~", "~"}, {"extension ]", "]"}, {"extension |", "|"},
		{"extension €", "€"}, {"extension form feed", "\f"},
		{"extension all together", "^{}\\[~]|€\f"},
		{"price in euro", "Sadece 5€"},

		// GSM-7 part boundaries: 160 / 161 and 153 x 2 / 153 x 2 + 1.
		{"159 septets", rep("a", 159)}, {"160 septets", rep("a", 160)}, {"161 septets", rep("a", 161)},
		{"306 septets", rep("a", 306)}, {"307 septets", rep("a", 307)},
		{"459 septets", rep("a", 459)}, {"460 septets", rep("a", 460)},
		{"158 + € fits in one part", rep("a", 158) + "€"},
		{"159 + € spills into a second part", rep("a", 159) + "€"},
		{"80 extension characters = 160 septets", rep("{", 80)},
		{"81 extension characters = 162 septets", rep("{", 81)},

		// An escape pair is never split across parts. These are the rare
		// cases where the part count depends on how the packing is counted.
		{"extension pair across the 153 boundary", rep("a", 152) + "{" + rep("a", 20)},
		{"extension pair exactly filling a part", rep("a", 151) + "{" + rep("a", 30)},
		{"306 septets with an escape pair at the first boundary", rep("a", 152) + "€" + rep("a", 152)},
		{"153 extension characters = 306 septets", rep("{", 153)},

		// UCS-2 part boundaries: 70 / 71 and 67 x 2 / 67 x 2 + 1.
		{"69 UCS-2 characters", rep("ş", 69)}, {"70 UCS-2 characters", rep("ş", 70)}, {"71 UCS-2 characters", rep("ş", 71)},
		{"134 UCS-2 characters", rep("ş", 134)}, {"135 UCS-2 characters", rep("ş", 135)},
		{"201 UCS-2 characters", rep("ş", 201)}, {"202 UCS-2 characters", rep("ş", 202)},
		{"one GSM-7 letter among UCS-2", "a" + rep("ş", 69)},

		// Emoji are one character and two UTF-16 units.
		{"one emoji", "😀"},
		{"three emoji", "😀😀😀"},
		{"emoji in an otherwise GSM-7 text", rep("a", 158) + "😀"},
		{"emoji filling the single part", rep("ş", 68) + "😀"},
		{"emoji straddling 70 units", rep("ş", 69) + "😀"},
		{"emoji at a part boundary", rep("ş", 66) + "😀" + rep("ş", 10)},
		{"emoji at a part boundary, two full parts", rep("ş", 66) + "😀" + rep("ş", 66)},
		{"emoji pairs across several parts", rep("😀", 100)},

		// NFD input is normalised first: a decomposed letter is one character.
		{"NFD ü composes (GSM-7)", norm.NFD.String("ü")},
		{"NFD ş composes (UCS-2)", norm.NFD.String("ş")},
		{"NFD İ composes", norm.NFD.String("İ")},
		{"NFD ç composes", norm.NFD.String("ç")},
		{"NFD ğ composes", norm.NFD.String("ğ")},
		{"NFD Café", norm.NFD.String("Café")},
		{"i with a combining dot has no composed form", "i̇"},
		{"a combining mark with no composition", "ấ"},
		{"NFD Gülşahnur", norm.NFD.String("Gülşahnur")},
		{"NFD at 161 characters", norm.NFD.String(rep("ü", 161))},
	}
	return cases
}

type goldenRow struct {
	name, text          string
	chars, units, parts int
	encoding            string
}

func goldenRows() []goldenRow {
	var rows []goldenRow
	for _, c := range goldenCases() {
		info := content.AnalyzeSMS(c.text)
		rows = append(rows, goldenRow{
			name:     c.name,
			text:     c.text,
			chars:    utf8.RuneCountInString(norm.NFC.String(c.text)),
			encoding: string(info.Encoding),
			units:    info.Units,
			parts:    info.Parts,
		})
	}
	return rows
}

// jsonString quotes s for JSON. Letters stay readable, but control characters,
// combining marks and other invisible characters are written as \uXXXX so the
// file means the same thing in any editor, and survives anything that would
// quietly normalise Unicode (an NFD input must stay NFD).
func jsonString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"':
			b.WriteString(`\"`)
		case r == '\\':
			b.WriteString(`\\`)
		case r < 0x20 || r == 0x7f || unicode.IsMark(r) || unicode.Is(unicode.Cf, r) || (r > 0x7f && unicode.IsSpace(r)):
			if r >= 0x10000 {
				r -= 0x10000
				fmt.Fprintf(&b, `\u%04x\u%04x`, 0xd800+(r>>10), 0xdc00+(r&0x3ff))
			} else {
				fmt.Fprintf(&b, `\u%04x`, r)
			}
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// goldenJSON renders the rows, one case per line, in table order.
func goldenJSON(rows []goldenRow) []byte {
	var b bytes.Buffer
	b.WriteString("[\n")
	for i, r := range rows {
		fmt.Fprintf(&b, `  {"name": %s, "text": %s, "chars": %d, "encoding": %s, "units": %d, "parts": %d}`,
			jsonString(r.name), jsonString(r.text), r.chars, jsonString(r.encoding), r.units, r.parts)
		if i < len(rows)-1 {
			b.WriteByte(',')
		}
		b.WriteByte('\n')
	}
	b.WriteString("]\n")
	return b.Bytes()
}

func TestSMSGoldenInputTable(t *testing.T) {
	cases := goldenCases()
	if len(cases) < 60 {
		t.Fatalf("the golden table has %d cases, want at least 60", len(cases))
	}
	seen := make(map[string]bool)
	for _, c := range cases {
		if seen[c.name] {
			t.Errorf("duplicate case name %q", c.name)
		}
		seen[c.name] = true
	}
}

// TestSMSGoldenFileIsUpToDate keeps the file the browser is tested against in
// step with AnalyzeSMS: a change to the server's counting fails here until the
// file is regenerated (and the TypeScript test then says whether the browser
// still agrees).
func TestSMSGoldenFileIsUpToDate(t *testing.T) {
	want := goldenJSON(goldenRows())
	path := filepath.FromSlash(goldenPath)
	if *update {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, want, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading the golden file: %v\nregenerate it with: go test ./internal/content -run TestSMSGolden -update", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("%s is out of date with AnalyzeSMS or the input table\nregenerate it with: go test ./internal/content -run TestSMSGolden -update", goldenPath)
	}
}
