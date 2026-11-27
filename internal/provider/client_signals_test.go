package provider_test

import (
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/arda-canli/campaign-composer/internal/messaging/contract"
	"github.com/arda-canli/campaign-composer/internal/platform/config"
	"github.com/arda-canli/campaign-composer/internal/provider"
	"github.com/arda-canli/campaign-composer/internal/provider/providertest"
	"github.com/arda-canli/campaign-composer/internal/providerclient"
)

// The mock exists to exercise the app's retry logic, so these tests drive it
// with the app's own client and check that every signal arrives as the type
// the worker reacts to.
func clientFor(t *testing.T, srv *providertest.Server) *providerclient.Client {
	t.Helper()
	c, err := providerclient.New(providerclient.Options{BaseURL: srv.URL, Token: config.Secret(srv.Token), HTTPClient: http.DefaultClient})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestClientSeesTheLimiterAs429WithRetryAfter(t *testing.T) {
	srv := startMock(t, contract.ChannelSMS, provider.MockOptions{RateLimit: 10}, nil)
	c := clientFor(t, srv)
	if _, err := c.Send(t.Context(), "a", smsReq); err != nil {
		t.Fatal(err)
	}

	_, err := c.Send(t.Context(), "b", smsReq)

	var rl *providerclient.RateLimitedError
	if !errors.As(err, &rl) || rl.RetryAfter != time.Second {
		t.Fatalf("err = %v, want RateLimitedError{RetryAfter: 1s}", err)
	}
	// The pause the client asks for is enough: a second later the same key goes through.
	srv.Clock.Advance(rl.RetryAfter)
	if res, err := c.Send(t.Context(), "b", smsReq); err != nil || res.Replayed {
		t.Errorf("after Retry-After: %+v, %v; want a first acceptance", res, err)
	}
}

func TestClientSeesALostAcknowledgementAsUnavailableAndTheRetryAsAReplay(t *testing.T) {
	srv := startMock(t, contract.ChannelSMS, provider.MockOptions{
		Faults: &scriptedFaults{seq: []provider.Fault{provider.FaultAckLost, provider.Fault5xx}},
	}, nil)
	c := clientFor(t, srv)

	_, err := c.Send(t.Context(), "k-lost", smsReq)
	var un *providerclient.UnavailableError
	if !errors.As(err, &un) || un.Status != http.StatusServiceUnavailable {
		t.Fatalf("ack-lost: err = %v, want UnavailableError 503", err)
	}
	res, err := c.Send(t.Context(), "k-lost", smsReq)
	if err != nil || !res.Replayed {
		t.Fatalf("retry of the lost acknowledgement = %+v, %v; want the stored message as a replay", res, err)
	}

	// A 5xx stored nothing: the retry is a first acceptance.
	if _, err := c.Send(t.Context(), "k-5xx", smsReq); !errors.As(err, &un) {
		t.Fatalf("5xx: err = %v, want UnavailableError", err)
	}
	if res, err := c.Send(t.Context(), "k-5xx", smsReq); err != nil || res.Replayed {
		t.Errorf("retry of the 5xx = %+v, %v; want a first acceptance", res, err)
	}
}

func TestClientSeesAMagicInvalidRecipientAsARejection(t *testing.T) {
	srv := startMock(t, contract.ChannelSMS, provider.MockOptions{}, nil)

	_, err := clientFor(t, srv).Send(t.Context(), "k", smsTo("+905001230000", "c1"))

	var rej *providerclient.RejectedError
	if !errors.As(err, &rej) || rej.Status != http.StatusBadRequest || rej.Code != contract.CodeInvalidRecipient {
		t.Errorf("err = %v, want RejectedError{400, invalid_recipient}: the message is failed, not retried", err)
	}
}
