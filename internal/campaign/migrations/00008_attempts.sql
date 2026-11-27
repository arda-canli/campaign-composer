-- +goose Up
-- Every provider attempt of a message, written by the send worker in the same
-- statement as the message's state change (D-020), so the record and the state
-- cannot disagree. Only a real call to the messaging service is an attempt:
-- a dedupe, a consent skip, a render failure or a pacer snooze sent nothing and
-- leaves no row.
--
-- attempt is the message's own attempt counter (messages.attempts) as it stood
-- when the call was made, not River's attempt number: River gives an attempt
-- back when a job snoozes after a 429, so the next call of the same message
-- would carry the same River number and collide here. It is 1, 2, 3 ... per
-- message, and a gap means a crash between counting an attempt and recording
-- its answer.
--
-- message_id has no foreign key, like delivery_events: the rows belong to the
-- campaign (they are deleted with it) and the send path should not take a lock
-- on the message row for a second time.
CREATE TABLE message_attempts (
    campaign_id uuid        NOT NULL REFERENCES campaigns (id) ON DELETE CASCADE,
    message_id  uuid        NOT NULL,
    channel     text        NOT NULL CHECK (channel IN ('sms', 'email')),
    attempt     int         NOT NULL,
    outcome     text        NOT NULL CHECK (outcome IN ('accepted', 'replayed', 'rate_limited', 'unavailable', 'timeout', 'rejected', 'network')),
    http_status int,                          -- null when no response arrived
    error_code  text,                         -- the provider's problem code, or ours
    started_at  timestamptz NOT NULL,
    duration_ms int         NOT NULL,
    PRIMARY KEY (message_id, attempt)
);
-- Serves the per-campaign counts (retries by cause) and the cascade delete.
CREATE INDEX message_attempts_campaign ON message_attempts (campaign_id, channel, outcome);

-- What Claude last proposed, kept apart from last_proposal. last_proposal is
-- the draft as Claude last saw it, so it follows the marketer's edits through a
-- question; last_proposed is written only when a run ends with a proposal, so
-- "Claude's proposal" stays what Claude wrote. A row from before this migration
-- has none, and the reader falls back to last_proposal.
--
-- pending_question is the question Claude asked and the marketer has not
-- answered, so a reload still shows it. It is model text, shown only to the
-- signed-in marketer.
ALTER TABLE composer_conversations
    ADD COLUMN last_proposed    jsonb,
    ADD COLUMN pending_question text;

-- +goose Down
ALTER TABLE composer_conversations
    DROP COLUMN pending_question,
    DROP COLUMN last_proposed;
DROP TABLE message_attempts;
