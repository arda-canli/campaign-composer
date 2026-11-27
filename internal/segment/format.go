package segment

import (
	"math"
	"strconv"
	"strings"
)

// formatAmount renders a TRY amount for people: thousands grouped with commas,
// whole amounts without decimals ("5,000"), others with at least two
// ("1,234,567.50"). It never rounds, so the text always matches the rule.
func formatAmount(v float64) string {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return strconv.FormatFloat(v, 'f', -1, 64)
	}

	s := strconv.FormatFloat(math.Abs(v), 'f', -1, 64)
	whole, frac, hasFrac := strings.Cut(s, ".")
	if hasFrac && len(frac) < 2 {
		frac += strings.Repeat("0", 2-len(frac))
	}

	var b strings.Builder
	if v < 0 {
		b.WriteByte('-')
	}
	for i := range len(whole) {
		if i > 0 && (len(whole)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteByte(whole[i])
	}
	if hasFrac {
		b.WriteByte('.')
		b.WriteString(frac)
	}
	return b.String()
}
