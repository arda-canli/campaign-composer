-- +goose Up
-- Recipient-level counters for the load tests (T4b). They live on the message
-- row so they survive a restart of the service, which the chaos tests do on
-- purpose, and so that writing them costs nothing extra on the hot path:
--   ack_lost     is set by the insert itself when the mock decided to lose the
--                acknowledgement of this very message;
--   replay_count is bumped only when a later request with the same
--                Idempotency-Key is answered from the stored row.
ALTER TABLE provider_messages
    ADD COLUMN ack_lost     boolean NOT NULL DEFAULT false,
    ADD COLUMN replay_count int     NOT NULL DEFAULT 0;

-- "How many distinct messages did this recipient get in this campaign?" is
-- the question behind S2, and the stats endpoint asks it per campaign. Both
-- services share this table, so the channel leads the index: a recipient who
-- gets one SMS and one email of a campaign has not received a duplicate. The
-- campaign-filtered stats are an index range scan on it.
DROP INDEX provider_messages_campaign_recipient;
CREATE INDEX provider_messages_campaign_recipient
    ON provider_messages (channel, campaign_ref, recipient)
    WHERE campaign_ref IS NOT NULL;

-- +goose Down
DROP INDEX provider_messages_campaign_recipient;
CREATE INDEX provider_messages_campaign_recipient
    ON provider_messages (campaign_ref, recipient)
    WHERE campaign_ref IS NOT NULL;
ALTER TABLE provider_messages
    DROP COLUMN replay_count,
    DROP COLUMN ack_lost;
