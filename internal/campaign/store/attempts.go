package store

import (
	"context"
	"fmt"
	"math"
	"time"

	"github.com/google/uuid"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
)

// validateAttempt refuses an attempt the database would refuse, with a message
// that says which part. It is a programming error of the caller, reported
// before the transition is tried so that nothing half-applies.
func validateAttempt(a *domain.Attempt) error {
	switch {
	case a.Number < 1:
		return fmt.Errorf("attempt number must be at least 1, got %d", a.Number)
	case !a.Outcome.Valid():
		return fmt.Errorf("attempt outcome %q is not one of the outcomes", a.Outcome)
	case a.HTTPStatus != 0 && (a.HTTPStatus < 100 || a.HTTPStatus > 599):
		return fmt.Errorf("attempt http status must be 0 or 100 to 599, got %d", a.HTTPStatus)
	case a.StartedAt.IsZero():
		return fmt.Errorf("attempt must say when it started")
	case a.Duration < 0 || a.Duration.Milliseconds() > math.MaxInt32:
		return fmt.Errorf("attempt duration must be between 0 and %d ms, got %s", math.MaxInt32, a.Duration)
	}
	return nil
}

// attemptArgs are the parameters of the attempt's part of transitionMessageSQL,
// all NULL when there is no attempt. A NULL attempt number is what tells the
// statement to insert nothing.
type attemptArgs struct {
	number     *int
	outcome    *string
	httpStatus *int
	errorCode  *string
	startedAt  *time.Time
	durationMS *int64
}

func newAttemptArgs(a *domain.Attempt) attemptArgs {
	if a == nil {
		return attemptArgs{}
	}
	outcome, ms := string(a.Outcome), a.Duration.Milliseconds()
	args := attemptArgs{number: &a.Number, outcome: &outcome, startedAt: &a.StartedAt, durationMS: &ms}
	if a.HTTPStatus != 0 {
		args.httpStatus = &a.HTTPStatus
	}
	if a.ErrorCode != "" {
		args.errorCode = &a.ErrorCode
	}
	return args
}

// AttemptsFor returns the message's recorded attempts in attempt order. A
// message with none has an empty list, not nil.
func (s *Store) AttemptsFor(ctx context.Context, messageID uuid.UUID) ([]domain.Attempt, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT attempt, outcome, http_status, error_code, started_at, duration_ms
		  FROM message_attempts
		 WHERE message_id = $1
		 ORDER BY attempt`, messageID)
	if err != nil {
		return nil, fmt.Errorf("list attempts of message %s: %w", messageID, err)
	}
	defer rows.Close()

	out := []domain.Attempt{}
	for rows.Next() {
		var (
			a          domain.Attempt
			outcome    string
			status     *int
			code       *string
			durationMS int64
		)
		if err := rows.Scan(&a.Number, &outcome, &status, &code, &a.StartedAt, &durationMS); err != nil {
			return nil, fmt.Errorf("list attempts of message %s: %w", messageID, err)
		}
		a.Outcome, a.ErrorCode = domain.AttemptOutcome(outcome), orEmpty(code)
		if status != nil {
			a.HTTPStatus = *status
		}
		a.StartedAt, a.Duration = utc(a.StartedAt), time.Duration(durationMS)*time.Millisecond
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list attempts of message %s: %w", messageID, err)
	}
	return out, nil
}
