package segment

import (
	"cmp"
	"strings"
)

// comparePaths orders error paths the way a reader expects: "conditions[2]"
// before "conditions[10]" (digit runs compare as numbers, not text), and a
// parent path before its children.
func comparePaths(a, b string) int {
	for a != "" && b != "" {
		ac, ar := nextChunk(a)
		bc, br := nextChunk(b)
		if c := compareChunks(ac, bc); c != 0 {
			return c
		}
		a, b = ar, br
	}
	return cmp.Compare(len(a), len(b))
}

// nextChunk splits off the leading run of digits, or of non-digits.
func nextChunk(s string) (chunk, rest string) {
	digits := isDigit(s[0])
	i := 1
	for i < len(s) && isDigit(s[i]) == digits {
		i++
	}
	return s[:i], s[i:]
}

func compareChunks(a, b string) int {
	if isDigit(a[0]) && isDigit(b[0]) {
		a, b = strings.TrimLeft(a, "0"), strings.TrimLeft(b, "0")
		if c := cmp.Compare(len(a), len(b)); c != 0 {
			return c
		}
	}
	return strings.Compare(a, b)
}

func isDigit(c byte) bool { return '0' <= c && c <= '9' }
