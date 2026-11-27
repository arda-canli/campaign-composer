-- +goose Up
-- Every message the sms-service or email-service accepted. One table serves
-- both channels (they share the messaging database, D-008); the channel
-- column and the unique key keep their idempotency spaces apart.
CREATE TABLE provider_messages (
    id              text        PRIMARY KEY,               -- sms_<uuidv7> / email_<uuidv7>
    channel         text        NOT NULL CHECK (channel IN ('sms', 'email')),
    idempotency_key text        NOT NULL,
    request_hash    bytea       NOT NULL,                  -- SHA-256 of the canonical request; tells a replay from a reuse
    recipient       text        NOT NULL,
    payload         jsonb       NOT NULL,                  -- the SendRequest, for inspection (the mock "logs the record")
    campaign_ref    text,                                  -- tags.campaign_id; load tests use it to look for duplicates
    status          text        NOT NULL,                  -- 'accepted' for now; the lifecycle arrives with T4c
    error_code      text,
    response        jsonb       NOT NULL,                  -- the exact SendResponse returned, replayed verbatim
    accepted_at     timestamptz NOT NULL,
    updated_at      timestamptz NOT NULL,
    UNIQUE (channel, idempotency_key)
);

CREATE INDEX provider_messages_campaign_recipient
    ON provider_messages (campaign_ref, recipient)
    WHERE campaign_ref IS NOT NULL;

-- +goose Down
DROP TABLE provider_messages;
