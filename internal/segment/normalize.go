package segment

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// FoldKey is the key under which two spellings of a value count as the same.
//
// It lower-cases with the Turkish letters in mind and is deliberately a bit
// more lenient than strict Turkish case rules: dotted and dotless i are one
// letter here, because people and models routinely type "Istanbul" or
// "ISTANBUL" for "İstanbul". Other diacritics are kept, so ş and s stay apart.
//
// It is exported so that whoever matches Turkish text against the catalog's
// values, a brief against the city names for instance, folds exactly as the
// validator does.
func FoldKey(s string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case 'İ', 'I', 'ı', 'i':
			return 'i'
		case '̇':
			// Combining dot above: "İ" written as "I" + U+0307 must fold like "İ".
			return -1
		}
		return unicode.ToLower(r)
	}, s)
}

// canonicalValue maps s onto the catalog's spelling of the same value. The
// first known value with an equal fold key wins.
func canonicalValue(s string, known []string) (string, bool) {
	key := FoldKey(s)
	for _, k := range known {
		if FoldKey(k) == key {
			return k, true
		}
	}
	return "", false
}

// closestValue returns the known value nearest to s by edit distance, if any
// is near enough to be a plausible typo (distance of at most a third of the
// value's length).
func closestValue(s string, known []string) (string, bool) {
	key := FoldKey(s)
	limit := utf8.RuneCountInString(key) / 3
	best, bestDist := "", limit+1
	for _, k := range known {
		if d := levenshtein(key, FoldKey(k)); d < bestDist {
			best, bestDist = k, d
		}
	}
	return best, bestDist <= limit
}

// levenshtein is the edit distance between a and b, counted in characters.
func levenshtein(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	if len(ra) == 0 {
		return len(rb)
	}
	prev := make([]int, len(rb)+1)
	cur := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return prev[len(rb)]
}

// ParseCustomerID returns s in canonical form (lower-case, 36 characters,
// hyphens after 8, 4, 4 and 4 digits) if it is a UUID written that way. Only
// that one spelling is accepted: braces, a "urn:uuid:" prefix and a missing
// hyphen are all legal for Postgres or other parsers, but two spellings of one
// ID would defeat the duplicate and contradiction checks, so there is one.
// Trimming whitespace is left to the caller.
func ParseCustomerID(s string) (string, bool) {
	if len(s) != 36 {
		return "", false
	}
	b := []byte(s)
	for i, c := range b {
		switch {
		case i == 8 || i == 13 || i == 18 || i == 23:
			if c != '-' {
				return "", false
			}
		case '0' <= c && c <= '9', 'a' <= c && c <= 'f':
		case 'A' <= c && c <= 'F':
			b[i] = c + ('a' - 'A')
		default:
			return "", false
		}
	}
	return string(b), true
}
