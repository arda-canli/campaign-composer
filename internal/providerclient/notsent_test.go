package providerclient_test

import (
	"context"
	"errors"
	"net"
	"net/http"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/arda-canli/campaign-composer/internal/providerclient"
)

// Acceptance #4 (T18): a failure before any byte was written is "not sent" (the
// outcome is known: nothing happened); a failure after is the unknown outcome
// the same-key retry exists for.

// timeoutErr is what a dial that hit its deadline reports.
type timeoutErr struct{}

func (timeoutErr) Error() string   { return "i/o timeout" }
func (timeoutErr) Timeout() bool   { return true }
func (timeoutErr) Temporary() bool { return true }

// clientDialing is a client whose connections come from dial.
func clientDialing(t *testing.T, baseURL string, dial func(ctx context.Context, network, addr string) (net.Conn, error)) *providerclient.Client {
	t.Helper()
	return newClient(t, baseURL, func(o *providerclient.Options) {
		o.HTTPClient = &http.Client{Transport: &http.Transport{DialContext: dial}}
	})
}

func TestSend_AFailureToConnectIsNotSent(t *testing.T) {
	dialErr := func(err error) func(context.Context, string, string) (net.Conn, error) {
		return func(context.Context, string, string) (net.Conn, error) { return nil, err }
	}
	tests := []struct {
		name string
		dial func(context.Context, string, string) (net.Conn, error)
		is   error // reachable through the chain
	}{
		{
			name: "the dial times out",
			dial: dialErr(&net.OpError{Op: "dial", Net: "tcp", Err: timeoutErr{}}),
		},
		{
			name: "the connection is refused",
			dial: dialErr(&net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}),
			is:   syscall.ECONNREFUSED,
		},
		{
			name: "the name does not resolve",
			dial: dialErr(&net.OpError{Op: "dial", Net: "tcp", Err: &net.DNSError{Err: "no such host", Name: "sms-service", IsNotFound: true}}),
		},
		{
			name: "a connect deadline that is not wrapped in a dial error",
			dial: dialErr(context.DeadlineExceeded),
			is:   context.DeadlineExceeded,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c := clientDialing(t, "http://sms-service.test:8090", tc.dial)

			_, err := c.Send(t.Context(), "k", smsReq)

			var notSent *providerclient.NotSentError
			if !errors.As(err, &notSent) {
				t.Fatalf("err = %T %v, want *NotSentError", err, err)
			}
			var unavailable *providerclient.UnavailableError
			if errors.As(err, &unavailable) {
				t.Errorf("err is also an *UnavailableError: the two must not be confused")
			}
			if tc.is != nil && !errors.Is(err, tc.is) {
				t.Errorf("errors.Is(err, %v) = false, want the cause to stay reachable", tc.is)
			}
		})
	}
}

func TestGet_AFailureToConnectIsNotSentToo(t *testing.T) {
	c := clientDialing(t, "http://sms-service.test:8090", func(context.Context, string, string) (net.Conn, error) {
		return nil, &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}
	})

	_, err := c.Get(t.Context(), "sms_1")

	var notSent *providerclient.NotSentError
	if !errors.As(err, &notSent) {
		t.Fatalf("err = %T %v, want *NotSentError", err, err)
	}
}

func TestSend_AFailureAfterTheRequestWasWrittenIsAnUnknownOutcome(t *testing.T) {
	tests := []struct {
		name    string
		handler http.HandlerFunc
	}{
		{
			name: "the server reads the request and drops the connection",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				hj, ok := w.(http.Hijacker)
				if !ok {
					return
				}
				if conn, _, err := hj.Hijack(); err == nil {
					_ = conn.Close()
				}
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake(t, tc.handler)

			_, err := newClient(t, f.URL).Send(t.Context(), "k", smsReq)

			var unavailable *providerclient.UnavailableError
			if !errors.As(err, &unavailable) {
				t.Fatalf("err = %T %v, want *UnavailableError", err, err)
			}
			var notSent *providerclient.NotSentError
			if errors.As(err, &notSent) {
				t.Error("a message the service had received was reported as not sent: it would be pause-and-retried without its key's history")
			}
			if got := f.calls.Load(); got != 1 {
				t.Errorf("server saw %d calls, want 1", got)
			}
		})
	}
}

// A request that times out while waiting for the answer has been written.
func TestSend_ATimeoutWaitingForTheAnswerIsNotNotSent(t *testing.T) {
	release := make(chan struct{})
	f := newFake(t, func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	})
	t.Cleanup(func() { close(release) })
	c := newClient(t, f.URL, func(o *providerclient.Options) { o.Timeout = 20 * time.Millisecond })

	_, err := c.Send(t.Context(), "k", smsReq)

	var notSent *providerclient.NotSentError
	if errors.As(err, &notSent) {
		t.Fatalf("err = %v: a request that was written and not answered is an unknown outcome", err)
	}
	var unavailable *providerclient.UnavailableError
	if !errors.As(err, &unavailable) || !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want *UnavailableError wrapping context.DeadlineExceeded", err)
	}
}

// Our own cancellation, during the dial, says nothing about the service: a
// shutdown must not pause the channel.
func TestSend_CancellationDuringTheDialIsNotNotSent(t *testing.T) {
	entered := make(chan struct{})
	var once atomic.Bool
	c := clientDialing(t, "http://sms-service.test:8090", func(ctx context.Context, _, _ string) (net.Conn, error) {
		if once.CompareAndSwap(false, true) {
			close(entered)
		}
		<-ctx.Done()
		return nil, &net.OpError{Op: "dial", Net: "tcp", Err: ctx.Err()}
	})
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		_, err := c.Send(ctx, "k", smsReq)
		done <- err
	}()
	<-entered
	cancel()

	err := <-done

	var notSent *providerclient.NotSentError
	if errors.As(err, &notSent) {
		t.Fatalf("err = %v: our own cancellation is not the service's fault", err)
	}
	var unavailable *providerclient.UnavailableError
	if !errors.As(err, &unavailable) || !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want *UnavailableError wrapping context.Canceled", err)
	}
}

// The caller's own deadline running out while connecting is not the service's
// fault either.
func TestSend_TheCallersDeadlineDuringTheDialIsNotNotSent(t *testing.T) {
	c := clientDialing(t, "http://sms-service.test:8090", func(ctx context.Context, _, _ string) (net.Conn, error) {
		<-ctx.Done()
		return nil, &net.OpError{Op: "dial", Net: "tcp", Err: timeoutErr{}}
	})
	ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(20*time.Millisecond))
	defer cancel()

	_, err := c.Send(ctx, "k", smsReq)

	var notSent *providerclient.NotSentError
	if errors.As(err, &notSent) {
		t.Fatalf("err = %v: the caller's deadline is not the service's fault", err)
	}
}

// A config test: the 300 ms is the whole point of the breaker's cheap
// detection, so it is pinned.
func TestDefaultDialerGivesUpAfter300Milliseconds(t *testing.T) {
	if got := providerclient.DefaultDialer().Timeout; got != 300*time.Millisecond {
		t.Errorf("dial timeout = %s, want 300ms (D-022)", got)
	}
}
