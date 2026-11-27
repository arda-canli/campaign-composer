package store

import (
	"strings"
	"unicode"
)

// foldFrom and foldTo are the letters [fold] maps, as the arguments of
// Postgres' translate(). They are constants, never built from input.
const (
	foldFrom = "İIıŞÇĞÖÜ"
	foldTo   = "iiişçğöü"
)

// foldSQL returns the SQL expression that folds col the way [fold] folds a
// search term, so both sides of a comparison are spelt alike whatever the
// database's locale does to non-ASCII letters.
func foldSQL(col string) string {
	return "lower(translate(" + col + ", '" + foldFrom + "', '" + foldTo + "'))"
}

// fold lower-cases s with the Turkish letters in mind. Dotted and dotless i
// are one letter, as in the segment package: "Isil" finds "Işıl" and
// "ILKER" finds "İlker". Other diacritics stay apart, so ş and s do not match.
func fold(s string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case 'İ', 'I', 'ı':
			return 'i'
		case 'Ş':
			return 'ş'
		case 'Ç':
			return 'ç'
		case 'Ğ':
			return 'ğ'
		case 'Ö':
			return 'ö'
		case 'Ü':
			return 'ü'
		}
		return unicode.ToLower(r)
	}, s)
}

// escapeLike makes s match literally inside a LIKE pattern (default escape
// character, the backslash).
func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// lookupCondition returns the WHERE condition for a FindCustomers query and
// adds its arguments. The query is trimmed and checked by the caller.
func lookupCondition(a *args, query string) string {
	if strings.Contains(query, "@") {
		// Seeded emails are lower case, and the column's unique index serves
		// an exact match.
		return "c.email = " + a.add(strings.ToLower(query))
	}
	if phone, ok := asPhone(query); ok {
		return "c.phone = " + a.add(phone)
	}

	tokens := strings.Fields(query)
	prefix := func(s string) string { return escapeLike(fold(s)) + "%" }
	first, last := foldSQL("c.first_name"), foldSQL("c.last_name")
	if len(tokens) == 1 {
		p := a.add(prefix(tokens[0]))
		return "(" + first + " LIKE " + p + " OR " + last + " LIKE " + p + ")"
	}
	// "Ayşe Yılmaz": the first token starts the first name and the rest the last.
	return first + " LIKE " + a.add(prefix(tokens[0])) + " AND " + last + " LIKE " + a.add(prefix(strings.Join(tokens[1:], " ")))
}

// asPhone recognises a phone number typed in common forms and returns it in
// E.164 for an exact lookup. It accepts "+90…", "90…", "0…" and the bare
// ten digits, with spaces, dashes and parentheses; anything with fewer than
// ten digits is not a phone number but a name that happens to be numeric.
func asPhone(q string) (string, bool) {
	plus := strings.HasPrefix(q, "+")
	var digits strings.Builder
	for _, r := range strings.TrimPrefix(q, "+") {
		switch {
		case r >= '0' && r <= '9':
			digits.WriteRune(r)
		case r == ' ' || r == '-' || r == '(' || r == ')':
		default:
			return "", false
		}
	}
	d := digits.String()
	if len(d) < 10 || len(d) > 15 {
		return "", false
	}
	switch {
	case plus:
		return "+" + d, true
	case len(d) == 12 && strings.HasPrefix(d, "90"):
		return "+" + d, true
	case len(d) == 11 && strings.HasPrefix(d, "0"):
		return "+9" + d, true
	case len(d) == 10:
		return "+90" + d, true
	}
	return "+" + d, true
}
