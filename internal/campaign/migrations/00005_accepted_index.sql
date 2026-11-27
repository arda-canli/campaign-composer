-- +goose Up
-- The reconciler looks for messages that were accepted by the provider and
-- have not heard back since (see internal/campaign/reconciler). Nearly every
-- message ends delivered or undelivered, so the ones still accepted are a tiny
-- slice of the table; a partial index holds only that slice. Each message
-- enters it when it is accepted and leaves it when its report arrives, so it
-- stays as small as the number of messages in flight, however many have ever
-- been sent. It is ordered by acceptance within a channel, which is the order
-- the reconciler asks in, oldest first.
CREATE INDEX messages_accepted_by_channel ON messages (channel, accepted_at) WHERE state = 'accepted';

-- When the reconciler last asked the provider about the message and left it
-- accepted; null until it has. The reconciler asks about the oldest messages
-- first and only a batch at a time, so without this a few messages the
-- provider never resolves would sit at the head of every run and starve the
-- newer ones. It is not in the index: it only filters the walk, and no index
-- needs rewriting when it is stamped.
ALTER TABLE messages ADD COLUMN reconcile_checked_at timestamptz;

-- +goose Down
ALTER TABLE messages DROP COLUMN reconcile_checked_at;
DROP INDEX messages_accepted_by_channel;
