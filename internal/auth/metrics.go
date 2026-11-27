package auth

import (
	"fmt"

	"github.com/prometheus/client_golang/prometheus"
)

// Values of the "result" label of auth_logins_total.
const (
	loginOK        = "ok"
	loginInvalid   = "invalid"
	loginThrottled = "throttled"
)

// Values of the "reason" label of auth_rejections_total.
const (
	rejectMissing   = "missing"
	rejectInvalid   = "invalid"
	rejectExpired   = "expired"
	rejectCrossSite = "cross_site"
)

type metrics struct {
	logins     *prometheus.CounterVec
	rejections *prometheus.CounterVec
}

// newMetrics registers the metrics on reg (nothing is registered when reg is
// nil, so the numbers still count but are not exposed). A name already taken
// on reg is an error, and what was registered before it is removed again, so
// a failed New leaves reg as it found it.
//
// Every series is created up front, so a dashboard sees 0 rather than a gap
// before the first event of each kind.
func newMetrics(reg prometheus.Registerer) (*metrics, error) {
	m := &metrics{
		logins: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "auth_logins_total",
			Help: "Sign-in attempts that reached the credential check, by result: ok, invalid (wrong username or password) or throttled (too many recent failures from the client).",
		}, []string{"result"}),
		rejections: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "auth_rejections_total",
			Help: "Requests refused before reaching a handler, by reason: missing (no session cookie), invalid (malformed, wrongly signed or for another user), expired, or cross_site (an unsafe method from another origin).",
		}, []string{"reason"}),
	}
	for _, result := range []string{loginOK, loginInvalid, loginThrottled} {
		m.logins.WithLabelValues(result)
	}
	for _, reason := range []string{rejectMissing, rejectInvalid, rejectExpired, rejectCrossSite} {
		m.rejections.WithLabelValues(reason)
	}
	if reg == nil {
		return m, nil
	}
	var registered []prometheus.Collector
	for _, c := range []prometheus.Collector{m.logins, m.rejections} {
		if err := reg.Register(c); err != nil {
			for _, done := range registered {
				reg.Unregister(done)
			}
			return nil, fmt.Errorf("register auth metrics: %w", err)
		}
		registered = append(registered, c)
	}
	return m, nil
}

func (m *metrics) login(result string)    { m.logins.WithLabelValues(result).Inc() }
func (m *metrics) rejected(reason string) { m.rejections.WithLabelValues(reason).Inc() }
