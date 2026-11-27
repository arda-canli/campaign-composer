package api_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/arda-canli/campaign-composer/internal/campaign/api"
)

// codeConst matches the names of the constants that hold an error code: the
// exported ones the packages share, and any unexported one that is added later.
var codeConst = regexp.MustCompile(`^[cC]ode[A-Z]`)

// writtenCodes finds every error code the system can write into
// messages.error_code by reading the constants of the packages that write them,
// so a code added to one of them tomorrow is found without anybody remembering
// to list it here:
//
//   - the send worker and the approval's materialise step (consent_revoked,
//     too_many_tries, too_long_after_render, campaign_failed, ...)
//   - the reconciler (status_unknown)
//   - the messaging contract's problem codes, which a rejection records as it
//     came (invalid_recipient, content_too_long, ...)
//   - the mock provider's delivery report codes (30003, 30005, bounced)
func writtenCodes(t *testing.T) map[string]string {
	t.Helper()
	dirs := []string{"../sender", "../approval", "../reconciler", "../../provider", "../../messaging/contract"}
	found := map[string]string{} // code -> where it is declared
	fset := token.NewFileSet()
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
				continue
			}
			file, err := parser.ParseFile(fset, filepath.Join(dir, e.Name()), nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			for _, decl := range file.Decls {
				gen, ok := decl.(*ast.GenDecl)
				if !ok || gen.Tok != token.CONST {
					continue
				}
				for _, spec := range gen.Specs {
					vs, ok := spec.(*ast.ValueSpec)
					if !ok {
						continue
					}
					for i, name := range vs.Names {
						lit, isLit := valueAt(vs, i)
						if !codeConst.MatchString(name.Name) || !isLit || lit.Kind != token.STRING {
							continue
						}
						code, err := strconv.Unquote(lit.Value)
						if err != nil {
							t.Fatal(err)
						}
						found[code] = dir + "/" + e.Name() + ": " + name.Name
					}
				}
			}
		}
	}
	return found
}

func valueAt(vs *ast.ValueSpec, i int) (*ast.BasicLit, bool) {
	if i >= len(vs.Values) {
		return nil, false
	}
	lit, ok := vs.Values[i].(*ast.BasicLit)
	return lit, ok
}

// Row 4: every code the system writes has a label that says in plain English
// what happened. The codes are read from the source, so a new one cannot be
// forgotten.
func TestReasonLabel_EveryCodeTheSystemWritesHasAPlainEnglishLabel(t *testing.T) {
	codes := writtenCodes(t)

	// The walk found the packages it was pointed at, not nothing.
	for _, known := range []string{"consent_revoked", "too_many_tries", "too_long_after_render", "campaign_failed", "status_unknown", "invalid_recipient", "30003", "30005", "bounced"} {
		if _, ok := codes[known]; !ok {
			t.Errorf("the walk over the source did not find %q: it reads the wrong files", known)
		}
	}
	if len(codes) < 20 {
		t.Errorf("the walk found %d codes, want at least 20: %v", len(codes), slices.Sorted(mapsKeys(codes)))
	}
	for code, where := range codes {
		label := api.ReasonLabel(code)
		switch {
		case label == "" || label == code:
			t.Errorf("code %q (%s) has no label of its own", code, where)
		case strings.Contains(label, "_"):
			t.Errorf("the label of %q is %q: it has an identifier in it, not words", code, label)
		case !strings.Contains(label, " "):
			t.Errorf("the label of %q is %q: it is not a sentence", code, label)
		}
	}
}

func mapsKeys(m map[string]string) func(yield func(string) bool) {
	return func(yield func(string) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}

func TestReasonLabel_AnUnknownCodeIsItsOwnLabel(t *testing.T) {
	for _, code := range []string{"some_new_code", "E1234", "Ünïcode"} {
		if got := api.ReasonLabel(code); got != code {
			t.Errorf("ReasonLabel(%q) = %q, want the code itself", code, got)
		}
	}
}

// A refusal with no problem code of its own is recorded as http_<status>.
func TestReasonLabel_AnHTTPStatusFallbackSaysWhichStatus(t *testing.T) {
	got := api.ReasonLabel("http_418")
	if !strings.Contains(got, "418") || strings.Contains(got, "_") {
		t.Errorf("ReasonLabel(http_418) = %q, want a sentence that names status 418", got)
	}
	// Not a status: it is just an unknown code.
	for _, code := range []string{"http_teapot", "http_", "http_99", "http_600", "http_0418", "http_-5", "http_4 18"} {
		if got := api.ReasonLabel(code); got != code {
			t.Errorf("ReasonLabel(%q) = %q, want the code itself", code, got)
		}
	}
	for _, code := range []string{"http_100", "http_404", "http_599"} {
		if got := api.ReasonLabel(code); got == code || !strings.Contains(got, strings.TrimPrefix(code, "http_")) {
			t.Errorf("ReasonLabel(%q) = %q, want a sentence naming the status", code, got)
		}
	}
}

func TestReasonLabel_AMessageThatEndedWithoutACodeSaysSo(t *testing.T) {
	if got := api.ReasonLabel(""); got != "No reason was recorded" {
		t.Errorf("ReasonLabel(\"\") = %q", got)
	}
}

// Spot checks of the wording the report screen shows.
func TestReasonLabel_TheWordingOfTheCommonOnes(t *testing.T) {
	for code, want := range map[string]string{
		"consent_revoked": "Consent withdrawn before sending",
		"too_many_tries":  "Gave up after the retry limit",
		"status_unknown":  "No delivery report ever arrived",
		"30003":           "Phone unreachable (switched off or out of coverage)",
		"bounced":         "Email bounced",
	} {
		if got := api.ReasonLabel(code); !strings.HasPrefix(got, want) {
			t.Errorf("ReasonLabel(%q) = %q, want it to start with %q", code, got, want)
		}
	}
}
