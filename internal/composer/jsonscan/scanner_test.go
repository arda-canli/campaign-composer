package jsonscan_test

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/google/go-cmp/cmp"

	"github.com/arda-canli/campaign-composer/internal/composer/jsonscan"
)

var proposalFields = []string{"name", "audience_summary", "sms_body", "email_subject", "email_body"}

// proposalJSON is a propose_campaign input with the traps of the format: a
// rule whose strings contain braces, quotes and escapes (all of which must be
// skipped), escapes of every kind in the copy, and characters of every UTF-8
// width.
const proposalJSON = `{
  "name": "Sepet hatırlatma ✨",
  "rule": {"conditions": [
    {"type": "attribute", "field": "city", "op": "in", "values": ["İstanbul", "}\"{", "[\\\"]", "ş\\"]},
    {"type": "event", "event": "cart_add", "op": "occurred_within_days", "days": 30, "min_count": 1}
  ]},
  "audience_summary": "İstanbul'daki \"sepeti\" bırakanlar \\ ve \/ yolu; 30 gün.\nİkinci satır",
  "channels": ["sms", "email"],
  "language": "tr",
  "sms_body": "Selam {{first_name}}, sepetin seni bekliyor! %30 indirim 😀 ş ş ğ ğ",
  "email_subject": "{{first_name}}, sepetindeki ürünler çok yakında bitiyor",
  "email_body": "Merhaba {{first_name}},\n\n\tSepetin hazır 😀 ✓ \b\f\r \"alıntı\" \\ ve \/ .\n"
}`

func expectedFields(t *testing.T, input string, fields []string) map[string]string {
	t.Helper()
	var all map[string]json.RawMessage
	if err := json.Unmarshal([]byte(input), &all); err != nil {
		t.Fatalf("test input is not valid JSON: %v", err)
	}
	want := map[string]string{}
	for _, f := range fields {
		raw, ok := all[f]
		if !ok {
			continue
		}
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			continue // not a string field
		}
		want[f] = s
	}
	return want
}

// feedAll feeds the fragments and returns every update in order.
func feedAll(s *jsonscan.Scanner, fragments []string) [][]jsonscan.Update {
	out := make([][]jsonscan.Update, len(fragments))
	for i, f := range fragments {
		out[i] = s.Feed(f)
	}
	return out
}

// bytewise splits s into one fragment per byte. strings.Split(s, "") would
// keep multi-byte characters whole, which is exactly what must not happen.
func bytewise(s string) []string {
	out := make([]string, len(s))
	for i := range len(s) {
		out[i] = s[i : i+1]
	}
	return out
}

func flatten(batches [][]jsonscan.Update) []jsonscan.Update {
	var out []jsonscan.Update
	for _, b := range batches {
		out = append(out, b...)
	}
	return out
}

// checkStream asserts the contract for a valid input: per field, every update
// extends the previous one and is whole characters, Done comes once and last,
// and the final text is what encoding/json decodes.
func checkStream(t *testing.T, label string, updates []jsonscan.Update, want map[string]string) {
	t.Helper()
	last := map[string]string{}
	done := map[string]int{}
	for _, u := range updates {
		if _, ok := want[u.Field]; !ok {
			t.Errorf("%s: update for unlisted or missing field %q", label, u.Field)
			continue
		}
		if done[u.Field] > 0 {
			t.Errorf("%s: %s updated after it was Done: %q", label, u.Field, u.Text)
		}
		if !utf8.ValidString(u.Text) || strings.ContainsRune(u.Text, utf8.RuneError) {
			t.Errorf("%s: %s update %q holds a broken character", label, u.Field, u.Text)
		}
		if !strings.HasPrefix(u.Text, last[u.Field]) {
			t.Errorf("%s: %s update %q does not extend the previous %q", label, u.Field, u.Text, last[u.Field])
		}
		last[u.Field] = u.Text
		if u.Done {
			done[u.Field]++
		}
	}
	for f, text := range want {
		if done[f] != 1 {
			t.Errorf("%s: %s was Done %d times, want once", label, f, done[f])
		}
		if last[f] != text {
			t.Errorf("%s: %s final text = %q, want %q", label, f, last[f], text)
		}
	}
}

func TestScannerFeedsOneByteAtATime(t *testing.T) {
	s := jsonscan.New(proposalFields...)
	updates := flatten(feedAll(s, bytewise(proposalJSON)))

	if err := s.Err(); err != nil {
		t.Fatalf("Err = %v", err)
	}
	checkStream(t, "1-byte", updates, expectedFields(t, proposalJSON, proposalFields))
	for _, u := range updates {
		if u.Field == "rule" || u.Field == "channels" || u.Field == "language" {
			t.Errorf("reported an unlisted field: %+v", u)
		}
	}
}

func TestScannerFeedsRandomChunkings(t *testing.T) {
	want := expectedFields(t, proposalJSON, proposalFields)
	rng := rand.New(rand.NewPCG(20261127, 9))
	for trial := range 200 {
		var frags []string
		for rest := proposalJSON; rest != ""; {
			n := min(rng.IntN(14), len(rest)) // zero-length fragments included
			frags, rest = append(frags, rest[:n]), rest[n:]
		}
		s := jsonscan.New(proposalFields...)
		updates := flatten(feedAll(s, frags))
		if err := s.Err(); err != nil {
			t.Fatalf("trial %d: Err = %v (fragments %q)", trial, err, frags)
		}
		checkStream(t, "random chunking", updates, want)
		if t.Failed() {
			t.Fatalf("trial %d failed with fragments %q", trial, frags)
		}
	}
}

func TestScannerFeedsEveryTwoWaySplit(t *testing.T) {
	want := expectedFields(t, proposalJSON, proposalFields)
	for cut := 0; cut <= len(proposalJSON); cut++ {
		s := jsonscan.New(proposalFields...)
		updates := flatten(feedAll(s, []string{proposalJSON[:cut], proposalJSON[cut:]}))
		if err := s.Err(); err != nil {
			t.Fatalf("cut %d: Err = %v", cut, err)
		}
		checkStream(t, "cut", updates, want)
		if t.Failed() {
			t.Fatalf("failed with the cut at byte %d (%q | %q)", cut, proposalJSON[max(0, cut-6):cut], proposalJSON[cut:min(len(proposalJSON), cut+6)])
		}
	}
}

func TestScannerSkipsNestedValuesWithTrickyStrings(t *testing.T) {
	const in = `{"rule":{"a":"}\"{","b":["]\\", {"name":"NOT THIS ONE"}],"c":{"sms_body":"nor this"}},"name":"real","sms_body":"also real"}`
	s := jsonscan.New("name", "sms_body")
	updates := flatten(feedAll(s, bytewise(in)))
	if err := s.Err(); err != nil {
		t.Fatalf("Err = %v", err)
	}
	checkStream(t, "nested", updates, map[string]string{"name": "real", "sms_body": "also real"})
}

func TestScannerReportsOnlyListedTopLevelKeys(t *testing.T) {
	const in = `{"zzz":"text","name":"a","num":12.5e3,"flag":true,"nothing":null,"list":["x"],"sms_body":"b"}`
	s := jsonscan.New("name", "sms_body")
	updates := flatten(feedAll(s, []string{in}))
	if err := s.Err(); err != nil {
		t.Fatalf("Err = %v", err)
	}
	checkStream(t, "unlisted", updates, map[string]string{"name": "a", "sms_body": "b"})
}

func TestScannerIgnoresNonStringValuesOfListedFields(t *testing.T) {
	s := jsonscan.New("name", "sms_body")
	updates := flatten(feedAll(s, []string{`{"name":5,"sms_body":null,"name2":"x"}`}))
	if err := s.Err(); err != nil || len(updates) != 0 {
		t.Errorf("Err = %v, updates = %+v; want neither (strict decoding is somebody else's job)", err, updates)
	}
}

func TestScannerEmptyStringIsDone(t *testing.T) {
	s := jsonscan.New("email_subject")
	got := s.Feed(`{"email_subject":""}`)
	want := []jsonscan.Update{{Field: "email_subject", Text: "", Done: true}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("updates (-want +got):\n%s", diff)
	}
}

func TestScannerKeyEscapesAreDecoded(t *testing.T) {
	s := jsonscan.New("name")
	got := s.Feed(`{"name":"x"}`)
	want := []jsonscan.Update{{Field: "name", Text: "x", Done: true}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("updates (-want +got):\n%s", diff)
	}
}

func TestScannerReportsADuplicateKeyOnlyOnce(t *testing.T) {
	s := jsonscan.New("name")
	updates := s.Feed(`{"name":"first","name":"second"}`)
	if err := s.Err(); err != nil {
		t.Fatalf("Err = %v", err)
	}
	want := []jsonscan.Update{{Field: "name", Text: "first", Done: true}}
	if diff := cmp.Diff(want, updates); diff != "" {
		t.Errorf("updates (-want +got):\n%s", diff)
	}
}

func TestScannerEmitsAtMostOneUpdatePerFieldPerFragment(t *testing.T) {
	s := jsonscan.New("name", "sms_body")
	got := s.Feed(`{"name":"ab","sms_body":"cd`)
	want := []jsonscan.Update{
		{Field: "name", Text: "ab", Done: true},
		{Field: "sms_body", Text: "cd"},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("updates (-want +got):\n%s", diff)
	}
	if got := s.Feed(`ef`); len(got) != 1 || got[0].Text != "cdef" {
		t.Errorf("second fragment gave %+v, want one update with the full prefix %q", got, "cdef")
	}
	if got := s.Feed(``); len(got) != 0 {
		t.Errorf("an empty fragment gave %+v, want nothing", got)
	}
}

func TestScannerHoldsBackIncompleteEscapesAndCharacters(t *testing.T) {
	tests := []struct {
		name  string
		frags []string
		want  []string // Text of each fragment's update, "" for none; the last is Done
		final string
	}{
		{
			name:  "ş split inside the unicode escape",
			frags: []string{`{"sms_body":"a\u01`, `5fb"}`},
			want:  []string{"a", "aşb"},
			final: "aşb",
		},
		{
			name:  "split right after the backslash",
			frags: []string{`{"sms_body":"a\`, `nb"}`},
			want:  []string{"a", "a\nb"},
			final: "a\nb",
		},
		{
			name:  "surrogate pair split between the halves",
			frags: []string{`{"sms_body":"x\ud83d`, `\ude00y"}`},
			want:  []string{"x", "x😀y"},
			final: "x😀y",
		},
		{
			name:  "surrogate pair split inside the second escape",
			frags: []string{`{"sms_body":"x\ud83d\ud`, `e00y"}`},
			want:  []string{"x", "x😀y"},
			final: "x😀y",
		},
		{
			name:  "raw 4-byte emoji split mid-rune",
			frags: []string{"{\"sms_body\":\"x\xf0\x9f", "\x98\x80y\"}"},
			want:  []string{"x", "x😀y"},
			final: "x😀y",
		},
		{
			name:  "raw 2-byte ş split mid-rune",
			frags: []string{"{\"sms_body\":\"a\xc5", "\x9fb\"}"},
			want:  []string{"a", "aşb"},
			final: "aşb",
		},
		{
			name:  "raw 3-byte split after one byte",
			frags: []string{"{\"sms_body\":\"a\xe2", "\x9c", "\x93b\"}"},
			want:  []string{"a", "", "a✓b"},
			final: "a✓b",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := jsonscan.New("sms_body")
			var got []string
			var all []jsonscan.Update
			for _, f := range tc.frags {
				ups := s.Feed(f)
				all = append(all, ups...)
				switch len(ups) {
				case 0:
					got = append(got, "")
				case 1:
					got = append(got, ups[0].Text)
				default:
					t.Fatalf("fragment %q gave %d updates, want at most one", f, len(ups))
				}
			}
			if err := s.Err(); err != nil {
				t.Fatalf("Err = %v", err)
			}
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Errorf("update texts per fragment (-want +got):\n%s", diff)
			}
			checkStream(t, tc.name, all, map[string]string{"sms_body": tc.final})
		})
	}
}

func TestScannerDecodesLikeEncodingJSONOnBrokenSurrogates(t *testing.T) {
	// Lone surrogate halves are invalid but legal JSON; the final strict decode
	// turns them into U+FFFD, and the stream must agree with what it will show.
	for _, in := range []string{
		`{"sms_body":"a\ud83dz"}`,
		`{"sms_body":"a\ud83d"}`,
		`{"sms_body":"a\ud83d\n"}`,
		`{"sms_body":"a\ude00b"}`,
		`{"sms_body":"a\ud83d😀b"}`,
		`{"sms_body":"a\ud83dAb"}`,
	} {
		want := expectedFields(t, in, []string{"sms_body"})["sms_body"]
		for _, frags := range [][]string{{in}, bytewise(in)} {
			s := jsonscan.New("sms_body")
			ups := flatten(feedAll(s, frags))
			if len(ups) == 0 || ups[len(ups)-1].Text != want || !ups[len(ups)-1].Done {
				t.Errorf("%s (%d fragments): updates %+v, want final %q", in, len(frags), ups, want)
			}
		}
	}
}

// escapeAll writes s as a JSON string with every non-ASCII character as
// \uXXXX (surrogate pairs where needed) and some ASCII ones too, the other
// way a producer may spell the same text.
func escapeAll(s string, rng *rand.Rand) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"' || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r < 0x20 || r >= 0x7f || rng.IntN(4) == 0:
			for _, u := range utf16.Encode([]rune{r}) {
				fmt.Fprintf(&b, `\u%04x`, u)
			}
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

func TestScannerMatchesEncodingJSONOnRandomText(t *testing.T) {
	alphabet := []rune("abcXYZ 09{}[]:,\\\"/\n\t\r\b\f\x01şğıİçöü✓😀\u2028\U0001F1F9")
	rng := rand.New(rand.NewPCG(7, 11))
	for trial := range 300 {
		runes := make([]rune, rng.IntN(40))
		for i := range runes {
			runes[i] = alphabet[rng.IntN(len(alphabet))]
		}
		text := string(runes)

		var encoded string
		if trial%2 == 0 {
			b, err := json.Marshal(text)
			if err != nil {
				t.Fatal(err)
			}
			encoded = string(b)
		} else {
			encoded = escapeAll(text, rng)
		}
		in := `{"x":[1,{"y":` + encoded + `}],"sms_body":` + encoded + `}`

		var frags []string
		for rest := in; rest != ""; {
			n := min(1+rng.IntN(6), len(rest))
			frags, rest = append(frags, rest[:n]), rest[n:]
		}
		s := jsonscan.New("sms_body")
		updates := flatten(feedAll(s, frags))
		if err := s.Err(); err != nil {
			t.Fatalf("trial %d: Err = %v for %s", trial, err, in)
		}
		checkStream(t, "random text", updates, map[string]string{"sms_body": text})
		if t.Failed() {
			t.Fatalf("trial %d failed for %s", trial, in)
		}
	}
}

func TestScannerGarbageSetsErrAndStopsReporting(t *testing.T) {
	tests := []struct{ name, in string }{
		{"not json", `hello`},
		{"array", `[1,2]`},
		{"missing colon", `{"name" "x"}`},
		{"missing value", `{"name":}`},
		{"unquoted key", `{name:"x"}`},
		{"trailing comma", `{"name":"x",}`},
		{"bad escape", `{"name":"ab\qcd"}`},
		{"bad hex digit", `{"name":"ab\u12G4"}`},
		{"bad escape in a key", `{"na\qme":"x"}`},
		{"bad literal", `{"other":tru3,"name":"x"}`},
		{"data after the object", `{"name":"x"} {"name":"y"}`},
		{"stray close", `{"name":"x"}}`},
		{"colon where a comma belongs", `{"name":"x":"y"}`},
		{"binary", "\x00\x01\x02\xff"},
	}
	for _, tc := range tests {
		for _, mode := range []string{"whole", "bytes"} {
			t.Run(tc.name+"/"+mode, func(t *testing.T) {
				s := jsonscan.New("name")
				frags := []string{tc.in}
				if mode == "bytes" {
					frags = bytewise(tc.in)
				}

				failedAt := -1
				for i, f := range frags {
					ups := s.Feed(f)
					if failedAt >= 0 && len(ups) != 0 {
						t.Fatalf("fragment %d gave updates %+v after the error", i, ups)
					}
					if failedAt < 0 && s.Err() != nil {
						failedAt = i
					}
				}
				if s.Err() == nil {
					t.Fatalf("Err = nil for %q", tc.in)
				}
				if ups := s.Feed(`,"name":"late"}`); len(ups) != 0 {
					t.Errorf("updates after the error: %+v", ups)
				}
				first := s.Err()
				s.Feed(`{{{`)
				if s.Err() != first { //nolint:errorlint // identity is the point: the first error is kept
					t.Errorf("Err changed from %v to %v; the first error must stick", first, s.Err())
				}
			})
		}
	}
}

func TestScannerWaitsOnTruncatedInputWithoutError(t *testing.T) {
	s := jsonscan.New("name")
	ups := s.Feed(`{"name":"abc`)
	if err := s.Err(); err != nil {
		t.Errorf("Err = %v; a truncated object is not a syntax error yet", err)
	}
	if len(ups) != 1 || ups[0].Done || ups[0].Text != "abc" {
		t.Errorf("updates = %+v, want the prefix %q, not Done", ups, "abc")
	}
}

func TestScannerToleratesWhitespaceAfterTheObject(t *testing.T) {
	s := jsonscan.New("name")
	s.Feed("{\"name\":\"x\"}\n \t\r\n")
	if err := s.Err(); err != nil {
		t.Errorf("Err = %v", err)
	}
}

func FuzzScannerNeverPanics(f *testing.F) {
	for _, seed := range []string{proposalJSON, `{"name":"\ud83d`, `{`, `{"a":{"b":[}]}}`, "{\"name\":\"\xf0\x9f"} {
		f.Add(seed, 3)
	}
	f.Fuzz(func(t *testing.T, in string, chunk int) {
		chunk = max(chunk%16, 1)
		s := jsonscan.New("name", "sms_body")
		last := map[string]string{}
		for rest := in; rest != ""; {
			n := min(chunk, len(rest))
			for _, u := range s.Feed(rest[:n]) {
				if !utf8.ValidString(u.Text) {
					t.Fatalf("update %+v holds invalid UTF-8", u)
				}
				if !strings.HasPrefix(u.Text, last[u.Field]) {
					t.Fatalf("update %+v does not extend %q", u, last[u.Field])
				}
				last[u.Field] = u.Text
			}
			rest = rest[n:]
		}
	})
}
