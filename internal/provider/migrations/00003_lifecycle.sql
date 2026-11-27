-- +goose Up
-- The mock delivery lifecycle (T4c). The plan is decided when a message is
-- accepted; the advancer applies it when next_transition_at is due, and the
-- dispatcher then posts the signed callback, tracked by the callback_*
-- columns. Both loops are driven by these rows, so a restart loses nothing.
ALTER TABLE provider_messages
    ADD COLUMN planned_status      text,
    ADD COLUMN planned_error_code  text,
    ADD COLUMN next_transition_at  timestamptz,
    ADD COLUMN callback_state      text NOT NULL DEFAULT 'none'
               CHECK (callback_state IN ('none', 'pending', 'in_flight', 'delivered', 'dead')),
    ADD COLUMN callback_attempts   int NOT NULL DEFAULT 0,
    ADD COLUMN callback_due_at     timestamptz,
    ADD COLUMN callback_last_error text;

-- Partial indexes keep both loops cheap however many finished messages pile up.
CREATE INDEX provider_messages_due ON provider_messages (next_transition_at) WHERE status = 'accepted';
CREATE INDEX provider_messages_callbacks ON provider_messages (callback_due_at) WHERE callback_state IN ('pending', 'in_flight');

-- +goose Down
DROP INDEX provider_messages_callbacks;
DROP INDEX provider_messages_due;
ALTER TABLE provider_messages
    DROP COLUMN callback_last_error,
    DROP COLUMN callback_due_at,
    DROP COLUMN callback_attempts,
    DROP COLUMN callback_state,
    DROP COLUMN next_transition_at,
    DROP COLUMN planned_error_code,
    DROP COLUMN planned_status;
