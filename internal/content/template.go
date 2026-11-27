// Package content parses, renders and checks campaign copy: personalisation
// templates, the character limits from the case (C1, C2), and SMS encoding
// analysis.
//
// Everything here is pure (no I/O, no clock), so the same code can validate a
// proposal at compose time and re-check each message right before sending.
package content

import (
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// Var describes one personalisation variable a template may use. The catalog
// of allowed variables is plain data, so adding one is a one-line change in
// DefaultVars.
type Var struct {
	// Name is the identifier used in templates as {{Name}}. It must equal the
	// key under which the Var is stored in the catalog.
	Name string
	// Fallback is rendered when the recipient has no value for the variable.
	// Choose text that keeps the sentence readable.
	Fallback string
	// MaxLen is the planning bound, in characters, on a real value. It sizes
	// the worst case when no audience-specific maximum is known. Render does
	// not truncate: a longer value renders in full, and callers catch that by
	// checking RenderedLen against the channel limit.
	MaxLen int
}

// VarFirstName is the personalisation variable for the recipient's first
// name, the only one the CRM can size.
const VarFirstName = "first_name"

// DefaultVars returns the allow-list of personalisation variables. Only
// first_name exists today. Each call returns a fresh map, so callers may
// modify their copy.
func DefaultVars() map[string]Var {
	return map[string]Var{
		VarFirstName: {Name: VarFirstName, Fallback: "Merhaba", MaxLen: 50},
	}
}

// Template is a parsed message with its variables resolved against a catalog.
// The zero Template is valid and renders to the empty string.
type Template struct {
	parts []part
}

// part is either a literal run or a variable occurrence. Variable parts keep
// a snapshot of what they need from the catalog, so a Template does not
// depend on the map it was parsed with.
type part struct {
	literal     string // NFC-normalised literal text; empty for variables
	name        string // variable name; empty for literals
	fallback    string // NFC-normalised
	fallbackLen int    // runes in fallback
	maxLen      int    // max(Var.MaxLen, fallbackLen)
}

func (p part) isVar() bool { return p.name != "" }

// value picks the text to render for a variable part.
func (p part) value(values map[string]string) string {
	// A whitespace-only value would leave "Selam  ," in the copy, so it is
	// treated as missing.
	if v := values[p.name]; strings.TrimSpace(v) != "" {
		return v
	}
	return p.fallback
}

// Parse reads src as a template against the catalog vars. The syntax is
// {{name}}, with optional spaces inside the braces; a single "{" or "}" is
// ordinary text. Anything else between "{{" and "}}", an unclosed "{{" and a
// stray "}}" are reported as issues.
//
// Every issue's Offset is a rune offset into src: the position of the "{{"
// that opens the problem tag, or of the stray "}}". Issues come back in
// offset order and carry no Field (Validate fills it in). When there are
// issues the returned Template is the zero value: a template that did not
// parse must never be rendered.
func Parse(src string, vars map[string]Var) (Template, []Issue) {
	runes := []rune(src)
	var (
		parts  []part
		issues []Issue
		lit    []rune
	)
	flush := func() {
		if len(lit) > 0 {
			parts = append(parts, part{literal: norm.NFC.String(string(lit))})
			lit = lit[:0]
		}
	}

	for i := 0; i < len(runes); {
		switch {
		case pairAt(runes, i, '{'):
			end := tagEnd(runes, i+2)
			if !pairAt(runes, end, '}') {
				// Ran into another "{{" or the end of input first.
				issues = append(issues, Issue{
					Code:    CodeMalformedTemplate,
					Message: `"{{" is never closed with "}}"`,
					Offset:  i,
				})
				i = end
				continue
			}
			p, issue := parseTag(string(runes[i+2:end]), i, vars)
			if issue != nil {
				issues = append(issues, *issue)
			} else {
				flush()
				parts = append(parts, p)
			}
			i = end + 2
		case pairAt(runes, i, '}'):
			issues = append(issues, Issue{
				Code:    CodeMalformedTemplate,
				Message: `"}}" has no matching "{{"`,
				Offset:  i,
			})
			i += 2
		default:
			lit = append(lit, runes[i])
			i++
		}
	}
	if len(issues) > 0 {
		return Template{}, issues
	}
	flush()
	return Template{parts: parts}, nil
}

// pairAt reports whether runes[i] and runes[i+1] both equal r.
func pairAt(runes []rune, i int, r rune) bool {
	return i >= 0 && i+1 < len(runes) && runes[i] == r && runes[i+1] == r
}

// tagEnd returns the index of the first "}}" or "{{" at or after from, or
// len(runes) if there is none. Stopping at a "{{" is what keeps one
// unclosed tag from swallowing the valid tags after it.
func tagEnd(runes []rune, from int) int {
	for j := from; j < len(runes); j++ {
		if pairAt(runes, j, '}') || pairAt(runes, j, '{') {
			return j
		}
	}
	return len(runes)
}

// parseTag resolves the text between "{{" and "}}". offset is where the tag
// starts, for error reporting.
func parseTag(inner string, offset int, vars map[string]Var) (part, *Issue) {
	name := strings.TrimSpace(inner)
	if !isVarName(name) {
		return part{}, &Issue{
			Code:    CodeMalformedTemplate,
			Message: fmt.Sprintf("%q is not a valid variable: use {{name}} with letters, digits and underscores", "{{"+inner+"}}"),
			Offset:  offset,
		}
	}
	v, ok := vars[name]
	if !ok {
		return part{}, &Issue{
			Code:    CodeUnknownVariable,
			Message: fmt.Sprintf("unknown variable %q (allowed: %s)", name, allowedNames(vars)),
			Offset:  offset,
		}
	}
	fb := norm.NFC.String(v.Fallback)
	fbLen := utf8.RuneCountInString(fb)
	return part{name: name, fallback: fb, fallbackLen: fbLen, maxLen: max(v.MaxLen, fbLen)}, nil
}

// isVarName reports whether s is a non-empty run of ASCII letters, digits and
// underscores.
func isVarName(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c != '_' && (c < '0' || c > '9') && (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') {
			return false
		}
	}
	return true
}

// allowedNames lists the catalog's variable names, sorted, for messages.
func allowedNames(vars map[string]Var) string {
	if len(vars) == 0 {
		return "none"
	}
	names := make([]string, 0, len(vars))
	for n := range vars {
		names = append(names, n)
	}
	sort.Strings(names)
	return strings.Join(names, ", ")
}

// Render substitutes values into the template and returns the result in NFC.
// A variable whose value is missing, empty or only whitespace renders as its
// Fallback. Values are inserted verbatim and never re-parsed, so a value
// containing "{{...}}" cannot inject another variable.
func (t Template) Render(values map[string]string) string {
	var b strings.Builder
	for _, p := range t.parts {
		if p.isVar() {
			b.WriteString(p.value(values))
		} else {
			b.WriteString(p.literal)
		}
	}
	// Normalise the whole output, not each piece: a combining mark at the
	// start of a value can compose with the last character of the literal.
	return norm.NFC.String(b.String())
}

// RenderedLen returns the length, in characters (runes after NFC), of what
// Render(values) produces. This is the number the channel limits apply to.
func (t Template) RenderedLen(values map[string]string) int {
	return utf8.RuneCountInString(t.Render(values))
}

// MaxRenderedLen is an upper bound on the rendered length for any recipient
// whose values respect the catalog: the literal characters plus, for each
// occurrence of a variable, the larger of its MaxLen and its Fallback length.
func (t Template) MaxRenderedLen() int {
	return t.maxLenWith(nil)
}

// maxLenWith is MaxRenderedLen with per-variable overrides: a variable
// present in worst is sized by that value (still at least its Fallback
// length, since a recipient with no value renders the fallback).
func (t Template) maxLenWith(worst MaxLens) int {
	n := 0
	for _, p := range t.parts {
		if !p.isVar() {
			n += utf8.RuneCountInString(p.literal)
			continue
		}
		if w, ok := worst[p.name]; ok {
			n += max(w, p.fallbackLen)
		} else {
			n += p.maxLen
		}
	}
	return n
}

// Vars returns the distinct variable names the template uses, in order of
// first use.
func (t Template) Vars() []string {
	names := []string{}
	seen := make(map[string]struct{})
	for _, p := range t.parts {
		if !p.isVar() {
			continue
		}
		if _, dup := seen[p.name]; dup {
			continue
		}
		seen[p.name] = struct{}{}
		names = append(names, p.name)
	}
	return names
}
