-- +goose Up
-- Delivery callbacks the app has applied or found stale. event_id is the
-- provider's deterministic id (one per message and status), so its primary key
-- is what makes a resent callback a no-op.
--
-- Only events about a message we hold are stored: an authenticated event for an
-- unknown message cannot be helped by a retry, so it is answered and dropped,
-- which is why message_id has no foreign key.
CREATE TABLE delivery_events (
    event_id            text        PRIMARY KEY,
    message_id          uuid        NOT NULL,
    channel             text        NOT NULL CHECK (channel IN ('sms', 'email')),
    status              text        NOT NULL CHECK (status IN ('delivered', 'undelivered')),
    provider_message_id text        NOT NULL,
    error_code          text,
    occurred_at         timestamptz NOT NULL,
    received_at         timestamptz NOT NULL,
    -- applied moved the message; stale arrived after the message had already
    -- finished (another report won, or the worker failed or skipped it).
    -- duplicate and ignored are answers only and never stored.
    outcome             text        NOT NULL CHECK (outcome IN ('applied', 'stale'))
);

-- +goose Down
DROP TABLE delivery_events;
