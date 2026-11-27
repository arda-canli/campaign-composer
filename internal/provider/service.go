package provider

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"github.com/arda-canli/campaign-composer/internal/messaging/contract"
	"github.com/arda-canli/campaign-composer/internal/platform/clock"
	"github.com/arda-canli/campaign-composer/internal/platform/logging"
)

// ServiceOptions configures NewService.
type ServiceOptions struct {
	// Channel is the one channel this process serves.
	Channel contract.Channel
	Store   Store
	// Clock stamps accepted_at and updated_at; nil means the system clock.
	Clock clock.Clock
	// NewUUID makes message ids; nil means uuid.NewV7. Version 7 ids sort by
	// creation time, which keeps the primary-key index append-mostly. The id
	// embeds the system time, not Clock: it is an identifier, not a record
	// of when the message was accepted.
	NewUUID func() (uuid.UUID, error)
	// Planner decides each message's mock fate at acceptance. Nil means no
	// plan is stored, so messages stay "accepted" forever; only tests of the
	// accept path run that way.
	Planner *Planner
	// Mock, when set, makes the service behave like a real provider under
	// load (latency, its own rate limit, faults, magic recipients) and count
	// what it did. Nil is the plain service, which prod mode uses.
	Mock *Mock
	// Log receives one line per accepted message; nil discards.
	Log *slog.Logger
}

// Service accepts and looks up messages for one channel. It is safe for
// concurrent use.
type Service struct {
	channel contract.Channel
	store   Store
	clock   clock.Clock
	newUUID func() (uuid.UUID, error)
	planner *Planner
	mock    *Mock
	log     *slog.Logger
}

// NewService validates o and returns a Service.
func NewService(o ServiceOptions) (*Service, error) {
	if !o.Channel.Valid() {
		return nil, fmt.Errorf("provider: invalid channel %q", o.Channel)
	}
	if o.Store == nil {
		return nil, errors.New("provider: a store is required")
	}
	s := &Service{channel: o.Channel, store: o.Store, clock: o.Clock, newUUID: o.NewUUID, planner: o.Planner, mock: o.Mock, log: o.Log}
	if s.clock == nil {
		s.clock = clock.Real{}
	}
	if s.newUUID == nil {
		s.newUUID = uuid.NewV7
	}
	if s.log == nil {
		s.log = slog.New(slog.DiscardHandler)
	}
	return s, nil
}

// SendResult is the outcome of Send.
type SendResult struct {
	Response contract.SendResponse
	// Replayed is true when the Idempotency-Key had been seen and Response
	// is the stored answer to the first request.
	Replayed bool
}

// Send validates and records a message under idempotency key key. A repeated
// key with an identical request returns the original response; a repeated key
// with a different request is rejected. Validation failures are *RejectError;
// storage failures are returned wrapped and are retryable. A mock-mode
// service can also fail with *RateLimitedError and *FaultError (see Mock).
func (s *Service) Send(ctx context.Context, key string, req contract.SendRequest) (SendResult, error) {
	res, err := s.send(ctx, key, req)
	if err != nil {
		s.noteRejection(err)
	}
	return res, err
}

func (s *Service) send(ctx context.Context, key string, req contract.SendRequest) (SendResult, error) {
	if err := ValidateKey(key); err != nil {
		return SendResult{}, err
	}
	var ackLost bool
	if s.mock != nil {
		var err error
		if ackLost, err = s.admit(ctx, key); err != nil {
			return SendResult{}, err
		}
	}
	if err := Validate(s.channel, req); err != nil {
		return SendResult{}, err
	}
	if s.mock != nil && magicOf(s.channel, req.To) == magicInvalid {
		return SendResult{}, s.mock.invalidRecipient()
	}

	// Request identity: json.Marshal of the decoded request. It is canonical
	// because struct fields come out in declaration order and Go sorts map
	// keys, so two requests that mean the same thing hash the same.
	payload, err := json.Marshal(req)
	if err != nil {
		return SendResult{}, fmt.Errorf("encode request: %w", err)
	}
	hash := sha256.Sum256(payload)

	rec, err := s.newRecord(key, req, payload, hash[:])
	if err != nil {
		return SendResult{}, err
	}
	// The flag rides on the insert, so a message whose acknowledgement is
	// lost is marked in the same statement that stores it. If another request
	// stored the key first, this insert changes nothing and the stored row
	// keeps whatever it had.
	rec.AckLost = ackLost
	stored, created, err := s.store.Insert(ctx, rec)
	if err != nil {
		return SendResult{}, fmt.Errorf("store message: %w", err)
	}
	if !created && !bytes.Equal(stored.RequestHash, hash[:]) {
		return SendResult{}, &RejectError{
			Code:   contract.CodeKeyReused,
			Detail: contract.HeaderIdempotencyKey + " was already used for a different request",
		}
	}

	var resp contract.SendResponse
	if err := json.Unmarshal(stored.Response, &resp); err != nil {
		return SendResult{}, fmt.Errorf("decode stored response of %s: %w", stored.ID, err)
	}
	s.logAccepted(ctx, stored, req.To, created)

	if s.mock != nil {
		if !created {
			if err := s.store.RecordReplay(ctx, stored.ID); err != nil {
				return SendResult{}, fmt.Errorf("record replay: %w", err)
			}
		} else {
			if magicOf(s.channel, req.To) == magicUndeliverable {
				s.mock.metrics.magic.WithLabelValues(magicKindUndeliverable).Inc()
			}
			if ackLost {
				s.mock.ackLostInjected()
				s.log.DebugContext(ctx, "mock lost the acknowledgement", slog.String("id", stored.ID), slog.String("idempotency_key", key))
				return SendResult{}, &FaultError{Kind: FaultAckLost}
			}
		}
	}
	return SendResult{Response: resp, Replayed: !created}, nil
}

// admit runs the mock's stages that precede validation: latency, then the
// rate limit and the random faults. A key that is already stored skips the
// last two: a real provider's idempotency cache answers a replay before its
// limiter, and a retry after a lost acknowledgement would otherwise be
// throttled for something the provider already did. The check is a cheap read,
// not a lock, so two concurrent first requests for one key can both pass it;
// each then pays a token (at most one more than strictly necessary) and the
// insert still stores the message once.
func (s *Service) admit(ctx context.Context, key string) (ackLost bool, err error) {
	if err := s.mock.pause(ctx); err != nil {
		return false, err
	}
	stored, err := s.store.HasKey(ctx, s.channel, key)
	if err != nil {
		return false, fmt.Errorf("look up key: %w", err)
	}
	if stored {
		return false, nil
	}
	if err := s.mock.takeToken(); err != nil {
		return false, err
	}
	return s.mock.injectFault()
}

// noteRejection counts a refused request by its problem code, for the stats.
func (s *Service) noteRejection(err error) {
	var rej *RejectError
	if s.mock != nil && errors.As(err, &rej) {
		s.mock.counts.reject(rej.Code)
	}
}

func (s *Service) newRecord(key string, req contract.SendRequest, payload, hash []byte) (Record, error) {
	u, err := s.newUUID()
	if err != nil {
		return Record{}, fmt.Errorf("generate message id: %w", err)
	}
	// Postgres keeps microseconds. Truncating up front makes the response we
	// build, the row we store and the row we read back agree exactly.
	now := s.clock.Now().UTC().Truncate(time.Microsecond)
	resp := contract.SendResponse{
		ID:             string(s.channel) + "_" + u.String(),
		Status:         contract.StatusAccepted,
		IdempotencyKey: key,
		AcceptedAt:     now,
	}
	encoded, err := json.Marshal(resp)
	if err != nil {
		return Record{}, fmt.Errorf("encode response: %w", err)
	}
	rec := Record{
		ID:             resp.ID,
		Channel:        s.channel,
		IdempotencyKey: key,
		RequestHash:    hash,
		Recipient:      req.To,
		Payload:        payload,
		CampaignRef:    req.Tags["campaign_id"],
		Status:         contract.StatusAccepted,
		Response:       encoded,
		AcceptedAt:     now,
		UpdatedAt:      now,
	}
	if s.planner != nil {
		plan := s.planner.Plan(s.channel, key, req.To)
		rec.PlannedStatus, rec.PlannedErrorCode = plan.Status, plan.ErrorCode
		// Same precision rule as the timestamps above.
		rec.NextTransitionAt = now.Add(plan.Delay).Truncate(time.Microsecond)
	}
	return rec, nil
}

// logAccepted writes the one line per accepted message. It names the
// recipient only in masked form and never the content. Replays are
// operationally interesting (they are what a lost acknowledgement looks like)
// but happen as often as the sender retries, so they log at Debug.
func (s *Service) logAccepted(ctx context.Context, rec Record, to string, created bool) {
	level, msg := slog.LevelInfo, "message accepted"
	if !created {
		level, msg = slog.LevelDebug, "message replayed"
	}
	s.log.LogAttrs(ctx, level, msg,
		slog.String("id", rec.ID),
		slog.String("idempotency_key", rec.IdempotencyKey),
		slog.String("channel", string(s.channel)),
		slog.Any("to", s.maskedRecipient(to)),
	)
}

// maskedRecipient returns to wrapped so that every formatting path masks it.
func (s *Service) maskedRecipient(to string) slog.LogValuer {
	if s.channel == contract.ChannelEmail {
		return logging.Email(to)
	}
	return logging.Phone(to)
}

// Get returns the message with the given id, with the recipient masked, or
// ErrNotFound. A message of the other channel counts as not found: both
// services share one table, and neither may reveal the other's messages.
func (s *Service) Get(ctx context.Context, id string) (contract.Message, error) {
	rec, err := s.store.Get(ctx, id)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return contract.Message{}, ErrNotFound
		}
		return contract.Message{}, fmt.Errorf("get message: %w", err)
	}
	if rec.Channel != s.channel {
		return contract.Message{}, ErrNotFound
	}
	to := logging.MaskPhone(rec.Recipient)
	if rec.Channel == contract.ChannelEmail {
		to = logging.MaskEmail(rec.Recipient)
	}
	return contract.Message{
		ID:             rec.ID,
		IdempotencyKey: rec.IdempotencyKey,
		Channel:        string(rec.Channel),
		Status:         rec.Status,
		To:             to,
		ErrorCode:      rec.ErrorCode,
		AcceptedAt:     rec.AcceptedAt,
		UpdatedAt:      rec.UpdatedAt,
	}, nil
}
