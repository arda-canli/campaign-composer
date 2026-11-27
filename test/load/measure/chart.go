package measure

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Series is one line of a chart. X and Y are the same length; a NaN Y leaves a
// gap.
type Series struct {
	Name string
	X, Y []float64
}

// Line is a horizontal reference, such as the cap.
type Line struct {
	Y     float64
	Label string
}

// Mark is a vertical reference, such as a kill.
type Mark struct {
	X     float64
	Label string
}

// Chart is a small line chart rendered as a self-contained SVG. It is light
// only (U10) and has no script, so it renders the same in a README, a browser
// and a PDF.
type Chart struct {
	Title, XLabel, YLabel string
	Series                []Series
	HLines                []Line
	VMarks                []Mark
}

// A palette that stays distinguishable on white and for the common colour
// vision differences; the reference lines are not in it.
var palette = []string{"#1f6feb", "#d9730d", "#1a9e6b", "#8250df", "#bf3989", "#57606a"}

const (
	width, height            = 960, 380
	left, right, top, bottom = 64, 24, 44, 52
	plotW, plotH             = width - left - right, height - top - bottom
	fontFamily               = "system-ui, -apple-system, 'Segoe UI', sans-serif"
	gridColour, textColour   = "#d8dee4", "#1f2328"
	capColour, markColour    = "#cf222e", "#6e7781"
)

// yMax is the top of the y axis: the largest of the data and the reference
// lines, so the cap line is always in view and data above it is never clipped,
// rounded up to a tidy number.
func (c Chart) yMax() float64 {
	m := 0.0
	for _, s := range c.Series {
		for _, y := range s.Y {
			if !math.IsNaN(y) && !math.IsInf(y, 0) {
				m = max(m, y)
			}
		}
	}
	for _, l := range c.HLines {
		m = max(m, l.Y)
	}
	if m <= 0 {
		return 1
	}
	return niceCeil(m * 1.05)
}

// niceCeil rounds v up to a tidy multiple of a power of ten (1, 1.2, 1.5, 2, 2.5,
// 3, 4, 5, 6, 8 or 10 times it), fine enough that a cap line at 100 sits on a
// 0-120 axis and not a 0-200 one.
func niceCeil(v float64) float64 {
	pow := math.Pow(10, math.Floor(math.Log10(v)))
	for _, step := range []float64{1, 1.2, 1.5, 2, 2.5, 3, 4, 5, 6, 8, 10} {
		if step*pow >= v {
			return step * pow
		}
	}
	return 10 * pow
}

func (c Chart) xRange() (lo, hi float64) {
	lo, hi = math.Inf(1), math.Inf(-1)
	for _, s := range c.Series {
		for i, x := range s.X {
			if i < len(s.Y) && !math.IsNaN(x) && !math.IsInf(x, 0) {
				lo, hi = min(lo, x), max(hi, x)
			}
		}
	}
	for _, m := range c.VMarks {
		lo, hi = min(lo, m.X), max(hi, m.X)
	}
	if math.IsInf(lo, 0) || hi <= lo {
		return 0, 1
	}
	return lo, hi
}

func esc(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

func num(v float64) string { return strconv.FormatFloat(v, 'f', 1, 64) }

// SVG renders the chart.
func (c Chart) SVG() string {
	ymax := c.yMax()
	xlo, xhi := c.xRange()
	px := func(x float64) float64 { return left + (x-xlo)/(xhi-xlo)*plotW }
	py := func(y float64) float64 { return top + plotH - y/ymax*plotH }

	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d" width="%d" height="%d" role="img" aria-label="%s" font-family="%s" font-size="12">`+"\n",
		width, height, width, height, esc(c.Title), esc(fontFamily))
	fmt.Fprintf(&b, `<rect width="%d" height="%d" fill="#ffffff"/>`+"\n", width, height)
	fmt.Fprintf(&b, `<text x="%d" y="22" font-size="15" font-weight="600" fill="%s">%s</text>`+"\n", left, textColour, esc(c.Title))

	// Grid and the y axis.
	for i := 0; i <= 5; i++ {
		y := ymax * float64(i) / 5
		fmt.Fprintf(&b, `<line x1="%d" y1="%s" x2="%d" y2="%s" stroke="%s" stroke-width="1"/>`+"\n", left, num(py(y)), left+plotW, num(py(y)), gridColour)
		fmt.Fprintf(&b, `<text x="%d" y="%s" text-anchor="end" fill="%s">%s</text>`+"\n", left-8, num(py(y)+4), textColour, strconv.FormatFloat(y, 'f', -1, 64))
	}
	for i := 0; i <= 6; i++ {
		x := xlo + (xhi-xlo)*float64(i)/6
		fmt.Fprintf(&b, `<text x="%s" y="%d" text-anchor="middle" fill="%s">%s</text>`+"\n", num(px(x)), top+plotH+18, textColour, strconv.FormatFloat(math.Round(x), 'f', -1, 64))
	}
	if c.XLabel != "" {
		fmt.Fprintf(&b, `<text x="%d" y="%d" text-anchor="middle" fill="%s">%s</text>`+"\n", left+plotW/2, height-10, textColour, esc(c.XLabel))
	}
	if c.YLabel != "" {
		fmt.Fprintf(&b, `<text transform="translate(16 %d) rotate(-90)" text-anchor="middle" fill="%s">%s</text>`+"\n", top+plotH/2, textColour, esc(c.YLabel))
	}

	// Reference lines under the data.
	for _, l := range c.HLines {
		fmt.Fprintf(&b, `<line x1="%d" y1="%s" x2="%d" y2="%s" stroke="%s" stroke-width="1.5" stroke-dasharray="6 4"/>`+"\n", left, num(py(l.Y)), left+plotW, num(py(l.Y)), capColour)
		fmt.Fprintf(&b, `<text x="%d" y="%s" text-anchor="end" fill="%s">%s</text>`+"\n", left+plotW-4, num(py(l.Y)-5), capColour, esc(l.Label))
	}
	for _, m := range c.VMarks {
		fmt.Fprintf(&b, `<line x1="%s" y1="%d" x2="%s" y2="%d" stroke="%s" stroke-width="1.5" stroke-dasharray="3 3"/>`+"\n", num(px(m.X)), top, num(px(m.X)), top+plotH, markColour)
		fmt.Fprintf(&b, `<text x="%s" y="%d" fill="%s" font-size="11">%s</text>`+"\n", num(px(m.X)+4), top+12, markColour, esc(m.Label))
	}

	// Data: one polyline per run of finite points, so a NaN is a gap.
	for si, s := range c.Series {
		colour := palette[si%len(palette)]
		var pts []string
		flush := func() {
			if len(pts) > 0 {
				fmt.Fprintf(&b, `<polyline fill="none" stroke="%s" stroke-width="1.6" stroke-linejoin="round" points="%s"/>`+"\n", colour, strings.Join(pts, " "))
				pts = pts[:0]
			}
		}
		for i := range s.X {
			if i >= len(s.Y) || math.IsNaN(s.Y[i]) || math.IsInf(s.Y[i], 0) || math.IsNaN(s.X[i]) {
				flush()
				continue
			}
			pts = append(pts, num(px(s.X[i]))+","+num(py(s.Y[i])))
		}
		flush()
	}
	// Legend, left to right under the title.
	lx := left
	for si, s := range c.Series {
		colour := palette[si%len(palette)]
		fmt.Fprintf(&b, `<line x1="%d" y1="40" x2="%d" y2="40" stroke="%s" stroke-width="3"/>`+"\n", lx, lx+18, colour)
		fmt.Fprintf(&b, `<text x="%d" y="44" fill="%s">%s</text>`+"\n", lx+24, textColour, esc(s.Name))
		lx += 40 + 7*len(s.Name)
	}
	b.WriteString("</svg>\n")
	return b.String()
}
