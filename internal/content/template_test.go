package content_test

import (
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/arda-canli/campaign-composer/internal/content"
)

const caseSubject = "{{first_name}}, sepetin seni bekliyor: %30 indirim içeride"

func mustParse(t *testing.T, src string, vars map[string]content.Var) content.Template {
	t.Helper()
	tpl, issues := content.Parse(src, vars)
	if len(issues) != 0 {
		t.Fatalf("Parse(%q) issues = %+v, want none", src, issues)
	}
	return tpl
}

// runeOffset returns the rune offset of the first occurrence of sub in s.
func runeOffset(t *testing.T, s, sub string) int {
	t.Helper()
	i := strings.Index(s, sub)
	if i < 0 {
		t.Fatalf("%q not found in %q", sub, s)
	}
	return utf8.RuneCountInString(s[:i])
}

func TestDefaultVars(t *testing.T) {
	vars := content.DefaultVars()
	if len(vars) != 1 {
		t.Fatalf("DefaultVars() has %d entries, want exactly first_name", len(vars))
	}
	fn, ok := vars["first_name"]
	if !ok {
		t.Fatal("first_name missing")
	}
	if fn.Fallback != "Merhaba" || fn.MaxLen != 50 {
		t.Fatalf("first_name = %+v, want Fallback=Merhaba MaxLen=50", fn)
	}
	// A caller mutating its copy must not affect later callers.
	vars["last_name"] = content.Var{}
	if len(content.DefaultVars()) != 1 {
		t.Fatal("DefaultVars() shares state between calls")
	}
}

func TestParseAcceptsVariableSpellings(t *testing.T) {
	for _, src := range []string{
		"Hi {{first_name}}!",
		"Hi {{ first_name }}!",
		"Hi {{first_name }}!",
		"Hi {{\tfirst_name}}!",
	} {
		tpl := mustParse(t, src, content.DefaultVars())
		if got := tpl.Render(map[string]string{"first_name": "Elif"}); got != "Hi Elif!" {
			t.Errorf("Parse(%q).Render = %q, want %q", src, got, "Hi Elif!")
		}
	}
}

func TestParseIssues(t *testing.T) {
	tests := []struct {
		name   string
		src    string
		code   string
		offset int // rune offset; -1 = skip the check
	}{
		{"unknown variable", "Hi {{last_name}}", "unknown_variable", 3},
		{"unknown variable is case sensitive", "{{First_Name}}", "unknown_variable", 0},
		{"unknown after valid one", "{{first_name}} {{coupon}}", "unknown_variable", 15},
		{"offsets count runes not bytes", "Merhaba İş {{coupon}}", "unknown_variable", 11},
		{"missing second closing brace", "Hi {{first_name}", "malformed_template", 3},
		{"missing closing braces at end", "Hi {{first_name", "malformed_template", 3},
		{"missing closing before next tag", "{{first_name} {{first_name}}", "malformed_template", 0},
		{"stray closing braces", "Hi first_name}}", "malformed_template", 13},
		{"stray closing braces after tag", "{{first_name}} }}", "malformed_template", 15},
		{"empty tag", "{{}}", "malformed_template", 0},
		{"blank tag", "Hi {{  }}", "malformed_template", 3},
		{"inner space in name", "{{first name}}", "malformed_template", 0},
		{"extra brace inside", "{{{first_name}}}", "malformed_template", 0},
		{"punctuation in name", "{{first-name}}", "malformed_template", 0},
		{"trailing open braces", "Hi {{", "malformed_template", 3},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tpl, issues := content.Parse(tc.src, content.DefaultVars())
			if len(issues) != 1 {
				t.Fatalf("Parse(%q) issues = %+v, want exactly 1", tc.src, issues)
			}
			got := issues[0]
			if got.Code != tc.code {
				t.Errorf("Code = %q, want %q", got.Code, tc.code)
			}
			if got.Offset != tc.offset {
				t.Errorf("Offset = %d, want %d", got.Offset, tc.offset)
			}
			if got.Message == "" {
				t.Error("Message is empty")
			}
			if got.Field != "" {
				t.Errorf("Field = %q, want empty (Parse does not know the field)", got.Field)
			}
			if out := tpl.Render(nil); out != "" {
				t.Errorf("template with issues renders %q, want the zero template", out)
			}
		})
	}
}

func TestParseUnknownVariableMessageNamesTheVariable(t *testing.T) {
	_, issues := content.Parse("{{last_name}}", content.DefaultVars())
	if len(issues) != 1 || !strings.Contains(issues[0].Message, "last_name") || !strings.Contains(issues[0].Message, "first_name") {
		t.Fatalf("issues = %+v, want a message naming last_name and the allowed first_name", issues)
	}
}

func TestParseReportsAllIssuesInOffsetOrder(t *testing.T) {
	src := "{{a}} ok {{first_name}} x}} {{b}} {{"
	_, issues := content.Parse(src, content.DefaultVars())
	wantCodes := []string{"unknown_variable", "malformed_template", "unknown_variable", "malformed_template"}
	if len(issues) != len(wantCodes) {
		t.Fatalf("issues = %+v, want %d", issues, len(wantCodes))
	}
	prev := -1
	for i, is := range issues {
		if is.Code != wantCodes[i] {
			t.Errorf("issue %d Code = %q, want %q", i, is.Code, wantCodes[i])
		}
		if is.Offset <= prev {
			t.Errorf("issue %d Offset = %d, not after %d", i, is.Offset, prev)
		}
		prev = is.Offset
	}
}

func TestParseUnclosedTagDoesNotSwallowTheNextTag(t *testing.T) {
	// "{{first_name}" is broken, but the valid-looking tag after it must
	// still be parsed (and here rejected) on its own.
	_, issues := content.Parse("{{first_name} {{coupon}}", content.DefaultVars())
	if len(issues) != 2 {
		t.Fatalf("issues = %+v, want two", issues)
	}
	if issues[0].Code != "malformed_template" || issues[0].Offset != 0 {
		t.Errorf("first issue = %+v, want malformed_template at 0", issues[0])
	}
	if issues[1].Code != "unknown_variable" || issues[1].Offset != 14 {
		t.Errorf("second issue = %+v, want unknown_variable at 14", issues[1])
	}
}

func TestParseLiteralBracesAreFine(t *testing.T) {
	src := "a { b } c {x} {first_name} }{ {"
	tpl := mustParse(t, src, content.DefaultVars())
	if got := tpl.Render(map[string]string{"first_name": "Elif"}); got != src {
		t.Fatalf("Render = %q, want the source unchanged %q", got, src)
	}
	if len(tpl.Vars()) != 0 {
		t.Fatalf("Vars() = %v, want none", tpl.Vars())
	}
}

func TestParseWithoutCatalogRejectsEveryVariable(t *testing.T) {
	_, issues := content.Parse("{{first_name}}", nil)
	if len(issues) != 1 || issues[0].Code != "unknown_variable" {
		t.Fatalf("issues = %+v, want one unknown_variable", issues)
	}
}

func TestParseEmptySource(t *testing.T) {
	tpl := mustParse(t, "", content.DefaultVars())
	if tpl.Render(nil) != "" || tpl.MaxRenderedLen() != 0 {
		t.Fatal("empty source should render to nothing")
	}
}

func TestVarsDistinctInOrderOfFirstUse(t *testing.T) {
	vars := map[string]content.Var{
		"first_name": {Name: "first_name", Fallback: "Merhaba", MaxLen: 50},
		"city":       {Name: "city", Fallback: "şehrin", MaxLen: 30},
		"code":       {Name: "code", Fallback: "KOD", MaxLen: 8},
	}
	tpl := mustParse(t, "{{city}} {{first_name}} {{city}} {{code}} {{first_name}}", vars)
	want := []string{"city", "first_name", "code"}
	if got := tpl.Vars(); !reflect.DeepEqual(got, want) {
		t.Fatalf("Vars() = %v, want %v", got, want)
	}
}

func TestRender(t *testing.T) {
	tpl := mustParse(t, "Selam {{first_name}}, {{ first_name }} için!", content.DefaultVars())
	tests := []struct {
		name   string
		values map[string]string
		want   string
	}{
		{"value substituted in every occurrence", map[string]string{"first_name": "Elif"}, "Selam Elif, Elif için!"},
		{"empty value falls back", map[string]string{"first_name": ""}, "Selam Merhaba, Merhaba için!"},
		{"missing key falls back", map[string]string{}, "Selam Merhaba, Merhaba için!"},
		{"nil map falls back", nil, "Selam Merhaba, Merhaba için!"},
		{"whitespace-only value falls back", map[string]string{"first_name": " \t "}, "Selam Merhaba, Merhaba için!"},
		{"unrelated keys are ignored", map[string]string{"city": "x", "first_name": "Ali"}, "Selam Ali, Ali için!"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tpl.Render(tc.values); got != tc.want {
				t.Fatalf("Render = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestRenderValueIsInsertedVerbatimNotReparsed(t *testing.T) {
	tpl := mustParse(t, "Hi {{first_name}}", content.DefaultVars())
	got := tpl.Render(map[string]string{"first_name": "{{first_name}}"})
	if got != "Hi {{first_name}}" {
		t.Fatalf("Render = %q, want the value inserted literally", got)
	}
}

func TestRenderIsNFC(t *testing.T) {
	// Decomposed literal text and a decomposed value both come out precomposed.
	tpl := mustParse(t, "Café {{first_name}}", content.DefaultVars())
	got := tpl.Render(map[string]string{"first_name": "Zümra"})
	if want := "Café Zümra"; got != want {
		t.Fatalf("Render = %q, want %q", got, want)
	}
}

func TestRenderNormalisesAcrossLiteralAndValueBoundary(t *testing.T) {
	// "I" at the end of the literal and a combining dot at the start of the
	// value compose into a single "İ".
	tpl := mustParse(t, "I{{first_name}}", content.DefaultVars())
	vals := map[string]string{"first_name": "̇zmir"}
	if got := tpl.Render(vals); got != "İzmir" {
		t.Fatalf("Render = %q, want İzmir", got)
	}
	if n := tpl.RenderedLen(vals); n != 5 {
		t.Fatalf("RenderedLen = %d, want 5", n)
	}
}

func TestRenderedLenMatchesRenderedRunes(t *testing.T) {
	tpl := mustParse(t, "Selam {{first_name}} 😀 ı", content.DefaultVars())
	for _, name := range []string{"", "Elif", "Zümra", "😀😀", strings.Repeat("ş", 60)} {
		vals := map[string]string{"first_name": name}
		if got, want := tpl.RenderedLen(vals), utf8.RuneCountInString(tpl.Render(vals)); got != want {
			t.Errorf("name %q: RenderedLen = %d, rendered runes = %d", name, got, want)
		}
	}
}

func TestMaxRenderedLen(t *testing.T) {
	t.Run("literal plus catalog max per occurrence", func(t *testing.T) {
		tpl := mustParse(t, "Hi {{first_name}} and {{first_name}}!", content.DefaultVars())
		// literal: "Hi " (3) + " and " (5) + "!" (1) = 9; variable: 50 each.
		if got, want := tpl.MaxRenderedLen(), 9+2*50; got != want {
			t.Fatalf("MaxRenderedLen = %d, want %d", got, want)
		}
	})
	t.Run("fallback longer than MaxLen wins", func(t *testing.T) {
		vars := map[string]content.Var{"first_name": {Name: "first_name", Fallback: "Değerli müşterimiz", MaxLen: 5}}
		tpl := mustParse(t, "{{first_name}}", vars)
		if got, want := tpl.MaxRenderedLen(), utf8.RuneCountInString("Değerli müşterimiz"); got != want {
			t.Fatalf("MaxRenderedLen = %d, want %d", got, want)
		}
	})
	t.Run("literal counted in runes after NFC", func(t *testing.T) {
		tpl := mustParse(t, "é😀ı", content.DefaultVars())
		if got := tpl.MaxRenderedLen(); got != 3 {
			t.Fatalf("MaxRenderedLen = %d, want 3", got)
		}
	})
	t.Run("no variables", func(t *testing.T) {
		tpl := mustParse(t, "plain", content.DefaultVars())
		if got := tpl.MaxRenderedLen(); got != 5 {
			t.Fatalf("MaxRenderedLen = %d, want 5", got)
		}
	})
}

func TestCaseBriefLengths(t *testing.T) {
	vars := content.DefaultVars()
	values := map[string]string{"first_name": "Elif"}

	sms := mustParse(t, strings.Replace(caseSMS, "Elif", "{{first_name}}", 1), vars)
	if got := sms.RenderedLen(values); got != 116 {
		t.Errorf("case SMS rendered for Elif = %d characters, want 116", got)
	}
	if got := sms.Render(values); got != caseSMS {
		t.Errorf("case SMS render = %q, want %q", got, caseSMS)
	}

	subject := mustParse(t, caseSubject, vars)
	if got := subject.RenderedLen(values); got != 48 {
		t.Errorf("case subject rendered for Elif = %d characters, want 48", got)
	}
}

func TestDecomposedAndPrecomposedInputCountTheSame(t *testing.T) {
	vars := content.DefaultVars()
	pre := mustParse(t, "Bugüne özel İndirim: Kaçırma {{first_name}}", vars)
	dec := mustParse(t, "Bugu\u0308ne o\u0308zel I\u0307ndirim: Kac\u0327\u0131rma {{first_name}}", vars)
	valsPre := map[string]string{"first_name": "Şükrü"}
	valsDec := map[string]string{"first_name": "S\u0327u\u0308kru\u0308"}
	if a, b := pre.Render(valsPre), dec.Render(valsDec); a != b {
		t.Fatalf("renders differ: %q vs %q", a, b)
	}
	if a, b := pre.RenderedLen(valsPre), dec.RenderedLen(valsDec); a != b {
		t.Fatalf("RenderedLen precomposed = %d, decomposed = %d, want equal", a, b)
	}
	if a, b := pre.MaxRenderedLen(), dec.MaxRenderedLen(); a != b {
		t.Fatalf("MaxRenderedLen precomposed = %d, decomposed = %d, want equal", a, b)
	}
}
