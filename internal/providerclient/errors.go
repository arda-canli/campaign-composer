package providerclient

import (
	"fmt"
	"time"
)

// The client classifies every failure into one of three types, and never
// retries by itself: the worker owns the retry policy because it also owns
// pacing and the channel pause.

// RateLimitedError means the service answered 429. The worker should pause
// the channel for RetryAfter and send the message again with the same key.
type RateLimitedError struct {
	// RetryAfter comes from the Retry-After header (seconds or HTTP date).
	// A missing or invalid header yields 1s; the value is capped at 60s.
	RetryAfter time.Duration
}

// Error implements error.
func (e *RateLimitedError) Error() string {
	return fmt.Sprintf("provider rate limited the request: retry after %s", e.RetryAfter)
}

// RejectedError means the service refused the request with a 4xx other than
// 429. Sending the same request again cannot succeed: the message is failed.
type RejectedError struct {
	Status int
	// Code is the contract's error code (contract.Code*), or "" when the
	// response was not a problem document.
	Code   string
	Detail string
}

// Error implements error.
func (e *RejectedError) Error() string {
	if e.Code == "" {
		return fmt.Sprintf("provider rejected the request: HTTP %d: %s", e.Status, e.Detail)
	}
	return fmt.Sprintf("provider rejected the request: HTTP %d %s: %s", e.Status, e.Code, e.Detail)
}

// UnavailableError means the outcome is unknown or the service is down: a
// 5xx, a timeout, a connection error, or a response that could not be read.
// The message may or may not have been accepted, so the caller retries with
// the same Idempotency-Key, which makes the retry safe.
type UnavailableError struct {
	// Status is the HTTP status when a response arrived, otherwise 0.
	Status int
	// Err is the underlying cause, if any (a net error, context.DeadlineExceeded,
	// a decode error). It is reachable with errors.Is and errors.As.
	Err error
}

// Error implements error.
func (e *UnavailableError) Error() string {
	switch {
	case e.Status != 0 && e.Err != nil:
		return fmt.Sprintf("provider unavailable: HTTP %d: %v", e.Status, e.Err)
	case e.Status != 0:
		return fmt.Sprintf("provider unavailable: HTTP %d", e.Status)
	default:
		return fmt.Sprintf("provider unavailable: %v", e.Err)
	}
}

// Unwrap returns the underlying cause.
func (e *UnavailableError) Unwrap() error { return e.Err }

// NotSentError means the request never reached the service: no connection was
// made, so not one byte of it was written. It is the one transport failure whose
// outcome is known (nothing happened), unlike an UnavailableError, whose message
// may or may not have been accepted. The worker uses the difference: a
// NotSentError means the service is not listening, which pauses the channel
// (the outage breaker) and costs the message no retry, while an unknown outcome
// is retried with the same key (S2).
//
// Get and Stats return it too, for the same failure.
type NotSentError struct {
	// Err is the connection failure (a refused or timed-out dial, a DNS
	// failure). It is reachable with errors.Is and errors.As.
	Err error
}

// Error implements error.
func (e *NotSentError) Error() string { return fmt.Sprintf("provider not reached: %v", e.Err) }

// Unwrap returns the underlying cause.
func (e *NotSentError) Unwrap() error { return e.Err }
