package measure

import (
	"encoding/xml"
	"errors"
	"io"
	"math"
	"strings"
	"testing"
)

func wellFormed(t *testing.T, svg string) {
	t.Helper()
	dec := xml.NewDecoder(strings.NewReader(svg))
	for {
		if _, err := dec.Token(); err != nil {
			if errors.Is(err, io.EOF) {
				return
			}
			t.Fatalf("the SVG is not well-formed XML: %v\n%.400s", err, svg)
		}
	}
}

func TestChart_SVG(t *testing.T) {
	c := Chart{
		Title:  "Sends per second <SMS> & email",
		XLabel: "seconds since approval", YLabel: "per second",
		Series: []Series{
			{Name: "sms", X: []float64{0, 1, 2, 3}, Y: []float64{0, 88, 90, 89}},
			{Name: "email", X: []float64{0, 1, 2, 3}, Y: []float64{0, 87, 91, 90}},
		},
		HLines: []Line{{Y: 100, Label: "cap 100/s"}},
		VMarks: []Mark{{X: 2, Label: "kill worker"}},
	}
	svg := c.SVG()
	wellFormed(t, svg)
	for _, want := range []string{"<svg", "viewBox", "Sends per second &lt;SMS&gt; &amp; email", "cap 100/s", "kill worker", ">sms<", ">email<", "seconds since approval"} {
		if !strings.Contains(svg, want) {
			t.Errorf("the SVG lacks %q", want)
		}
	}
	if n := strings.Count(svg, "<polyline"); n != 2 {
		t.Errorf("polylines = %d, want one per series (2)", n)
	}
}

func TestChart_LightOnly(t *testing.T) {
	svg := Chart{Title: "t", Series: []Series{{Name: "a", X: []float64{0, 1}, Y: []float64{1, 2}}}}.SVG()
	if strings.Contains(svg, "prefers-color-scheme") || strings.Contains(strings.ToLower(svg), "#000000") {
		t.Error("U10: the charts are light only, with no dark variant")
	}
	if !strings.Contains(svg, `fill="#ffffff"`) {
		t.Error("the chart has no explicit white background")
	}
}

func TestChart_TheCapLineIsAlwaysInView(t *testing.T) {
	// Data far below the cap must not push the cap off the chart: the point of
	// the chart is the distance to the line.
	c := Chart{Title: "t", Series: []Series{{Name: "a", X: []float64{0, 1}, Y: []float64{10, 20}}}, HLines: []Line{{Y: 100, Label: "cap"}}}
	if got := c.yMax(); got < 100 {
		t.Errorf("yMax = %v, want at least the cap line (100)", got)
	}
	// And data above the cap must not be clipped.
	c.Series[0].Y = []float64{10, 130}
	if got := c.yMax(); got < 130 {
		t.Errorf("yMax = %v, want at least the data (130)", got)
	}
}

func TestChart_SkipsNaNAndSurvivesEmptySeries(t *testing.T) {
	c := Chart{Title: "t", Series: []Series{
		{Name: "gappy", X: []float64{0, 1, 2}, Y: []float64{1, math.NaN(), 3}},
		{Name: "empty"},
	}}
	svg := c.SVG()
	wellFormed(t, svg)
	if strings.Contains(svg, "NaN") || strings.Contains(svg, "Inf") {
		t.Error("a NaN or Inf reached the SVG")
	}
	if got := (Chart{Title: "nothing"}).SVG(); !strings.Contains(got, "<svg") {
		t.Error("a chart without series produced no SVG")
	}
}

func TestChart_TheScaleHugsTheCapLine(t *testing.T) {
	// Data at 90 a second with a cap line at 100 should not be drawn on a 0-200
	// axis: half the plot would be empty and the margin to the cap, which is the
	// point of the chart, would be squeezed.
	c := Chart{Title: "t", Series: []Series{{Name: "a", X: []float64{0, 1}, Y: []float64{88, 91}}}, HLines: []Line{{Y: 100, Label: "cap"}}}
	if got := c.yMax(); got < 100 || got > 120 {
		t.Errorf("yMax = %v, want between the cap (100) and 120", got)
	}
}
