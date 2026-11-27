// Package provider implements the messaging service behind sms-service and
// email-service: one binary, one channel per process. It accepts messages
// over the contract in internal/messaging/contract, deduplicates them by
// Idempotency-Key, and records them. service.go is the HTTP-free core; http.go
// carries the API.
//
// # Mock mode
//
// In mock mode the service imitates a real provider under load, so that the
// app's retry, pacing and idempotency logic meets the failures it was built
// for (RS3, S2). A Mock adds these stages to POST /v1/messages, in this order,
// after authentication and the Idempotency-Key check:
//
//  1. Latency: a seeded delay in [MOCK_LATENCY_MIN, MOCK_LATENCY_MAX]. Every
//     request pays it, replays and refusals included.
//  2. The service's own rate limit: a token bucket of MOCK_RATE_LIMIT requests
//     per second with a burst of max(1, limit/10). It is where most 429s come
//     from. Out of tokens, the answer is 429 with Retry-After in whole seconds
//     (at least 1) and the provider's wording: Twilio's "20429 Too Many
//     Requests" for SMS, Resend's message for email. A key that is already
//     stored skips this stage and the next: a real provider's idempotency
//     cache answers before its limiter, and a retry after a lost
//     acknowledgement must not be throttled for something already done.
//  3. Random faults, one seeded draw per request (MOCK_FAULT_SEED); a retry of
//     the same key draws again and can succeed:
//     MOCK_FAULT_429_RATE answers 429 with Retry-After: 1;
//     MOCK_FAULT_5XX_RATE answers 503 before storing anything;
//     MOCK_FAULT_ACK_LOST_RATE stores the message and then answers 503, so the
//     retry with the same key is answered from the store as a replay. That is
//     the path the S2 load test must prove. MOCK_FAULTS=off turns all three
//     and the latency off at once.
//  4. Validation, then the magic recipients below.
//  5. Otherwise the message is stored and answered 202.
//
// # Magic recipients
//
// Some recipients fail in a known way, every time, so a test or a demo can
// provoke a specific failure without configuration:
//
//	Recipient                       Result
//	SMS +90500...0000               400 invalid_recipient ("21211 invalid 'To' number"), never stored
//	SMS +90500...0001               accepted, later undelivered with code 30003
//	email invalid@anything          400 invalid_recipient
//	email bounce@anything           accepted, later undelivered with code "bounced"
//
// An SMS number is magic only under the reserved +90500 prefix. Every other
// number, +90555...0000 included, is an ordinary one: the crm seed generates
// +90555 numbers, a few of which end 0000 or 0001 by chance, and those must
// not fail. The email local part is matched without regard to case; the seed's
// local parts (first.last<N>) never equal "invalid" or "bounce".
//
// They apply to mock mode only.
//
// # Counters
//
// GET /v1/stats?campaign_id= (mock mode, bearer auth) reports what the mock
// did; see Stats. The count that matters for S2 is made at the recipient: the
// number of distinct accepted messages for each (campaign_id tag, recipient).
// Above 1 is a duplicate at the person. Each stored message also records
// whether its acknowledgement was lost and how often it was replayed, so
// the counters survive a restart of the service.
//
// The mock's own metrics are provider_faults_injected_total{kind},
// provider_rate_limited_total{source} and provider_magic_total{kind}.
package provider
