package sender_test

import (
	"testing"

	"github.com/prometheus/client_golang/prometheus"
)

// sample is what a test needs from one Prometheus series.
type sample struct {
	found bool
	// value is a counter's or gauge's value; for a histogram, count and sum
	// are set instead.
	value, sum float64
	count      uint64
}

// find returns the first series of the metric called name whose labels include
// want.
func find(t *testing.T, reg *prometheus.Registry, name string, want map[string]string) sample {
	t.Helper()
	families, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	for _, fam := range families {
		if fam.GetName() != name {
			continue
		}
	series:
		for _, m := range fam.GetMetric() {
			have := map[string]string{}
			for _, l := range m.GetLabel() {
				have[l.GetName()] = l.GetValue()
			}
			for k, v := range want {
				if have[k] != v {
					continue series
				}
			}
			s := sample{found: true}
			switch {
			case m.GetCounter() != nil:
				s.value = m.GetCounter().GetValue()
			case m.GetGauge() != nil:
				s.value = m.GetGauge().GetValue()
			case m.GetHistogram() != nil:
				s.count, s.sum = m.GetHistogram().GetSampleCount(), m.GetHistogram().GetSampleSum()
			}
			return s
		}
	}
	return sample{}
}

// metric returns a counter's or gauge's value, or a histogram's observation
// count. A series that does not exist reads as 0.
func metric(t *testing.T, reg *prometheus.Registry, name string, want map[string]string) float64 {
	t.Helper()
	s := find(t, reg, name, want)
	if s.count > 0 {
		return float64(s.count)
	}
	return s.value
}

// metricSum returns the sum of a histogram's observations.
func metricSum(t *testing.T, reg *prometheus.Registry, name string, want map[string]string) float64 {
	t.Helper()
	return find(t, reg, name, want).sum
}
