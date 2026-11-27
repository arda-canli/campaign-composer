-- +goose Up
-- The campaign and its messages. River's own tables are not here: River ships
-- its migrator, which runs after goose under the same lock (see
-- campaign/queue).
CREATE TABLE campaigns (
    id                 uuid        PRIMARY KEY,  -- UUIDv7, so ids sort by creation time
    name               text        NOT NULL,
    brief              text        NOT NULL,
    status             text        NOT NULL CHECK (status IN ('draft', 'approving', 'sending', 'completed', 'failed')),
    rule               jsonb,                    -- normalised segment.Rule; null until proposed
    rule_description   text,
    sms_body           text,
    email_subject      text,
    email_body         text,
    audience           jsonb,                    -- last count shown: {total, sms, email, max_first_name_len}
    approved_by        text,
    approved_at        timestamptz,
    materialize_cursor jsonb       NOT NULL DEFAULT '{}',
    materialized_at    timestamptz,
    completed_at       timestamptz,
    failure_reason     text,
    version            int         NOT NULL DEFAULT 1,  -- optimistic concurrency for draft edits
    created_at         timestamptz NOT NULL,
    updated_at         timestamptz NOT NULL
);
CREATE INDEX campaigns_status ON campaigns (status, created_at DESC);

CREATE TABLE messages (
    -- MessageID(campaign, customer, channel): also the provider's Idempotency-Key.
    id                  uuid        PRIMARY KEY,
    campaign_id         uuid        NOT NULL REFERENCES campaigns (id) ON DELETE CASCADE,
    customer_id         uuid        NOT NULL,
    channel             text        NOT NULL CHECK (channel IN ('sms', 'email')),
    address             text        NOT NULL,    -- PII: masked in every log line
    vars                jsonb       NOT NULL,    -- {"first_name": "Elif"}
    language            text,
    state               text        NOT NULL CHECK (state IN ('queued', 'sending', 'accepted', 'delivered', 'undelivered', 'failed', 'skipped')),
    attempts            int         NOT NULL DEFAULT 0,
    provider_message_id text,
    error_code          text,
    error_detail        text,
    queued_at           timestamptz NOT NULL,
    accepted_at         timestamptz,
    finished_at         timestamptz,
    updated_at          timestamptz NOT NULL
);
-- Serves the live counts: GROUP BY channel, state for one campaign.
CREATE INDEX messages_campaign_channel_state ON messages (campaign_id, channel, state);

-- +goose Down
DROP TABLE messages;
DROP TABLE campaigns;
