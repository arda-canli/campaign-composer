-- +goose Up
-- The composer: one run at a time per campaign, and the conversation with
-- Claude that refines it (docs/plan/composer-design.md §1 and §7).
--
-- A run holds a lease on its campaign: compose_run_id names the holder and
-- compose_lease_until is when the lease lapses unless renewed. A crashed
-- process leaves a lease that simply expires, so a campaign is never stuck
-- composing. compose_runs counts the runs ever started on the campaign and
-- caps them.
ALTER TABLE campaigns
    ADD COLUMN compose_run_id      uuid,
    ADD COLUMN compose_lease_until timestamptz,
    ADD COLUMN compose_runs        int NOT NULL DEFAULT 0;

-- One row per campaign that has a conversation. The fingerprint says what the
-- conversation was built with (model, prompt, effort, tools): when it differs
-- from the running one, the turns are not replayed, because a thinking block's
-- signature binds all of them.
CREATE TABLE composer_conversations (
    campaign_id   uuid        PRIMARY KEY REFERENCES campaigns (id) ON DELETE CASCADE,
    fingerprint   text        NOT NULL,
    last_day      date        NOT NULL,           -- the marketer's date of the last run, to say when the day changed
    owed          jsonb       NOT NULL DEFAULT '[]', -- tool results the last assistant message is still owed
    last_proposal jsonb,                          -- the copy Claude last saw, to tell the marketer's edits
    created_at    timestamptz NOT NULL,
    updated_at    timestamptz NOT NULL
);

-- The conversation, one row per message, in order. content is bytes and not
-- jsonb on purpose: an assistant turn is replayed byte for byte (preserved
-- thinking and its signature), and jsonb would re-serialise it. Turns belong
-- to the conversation, so resetting a conversation takes its turns with it.
CREATE TABLE composer_turns (
    campaign_id uuid        NOT NULL REFERENCES composer_conversations (campaign_id) ON DELETE CASCADE,
    seq         int         NOT NULL,
    role        text        NOT NULL CHECK (role IN ('user', 'assistant', 'system')),
    content     bytea       NOT NULL,
    created_at  timestamptz NOT NULL,
    PRIMARY KEY (campaign_id, seq)
);

-- The history and the cost record of every run that finished.
CREATE TABLE composer_runs (
    id                 uuid        PRIMARY KEY,
    campaign_id        uuid        NOT NULL REFERENCES campaigns (id) ON DELETE CASCADE,
    kind               text        NOT NULL CHECK (kind IN ('brief', 'message', 'answer')),
    end_state          text        NOT NULL CHECK (end_state IN ('proposed', 'question', 'failed', 'canceled')),
    failure_code       text,
    turns              int         NOT NULL,
    repairs            int         NOT NULL,
    input_tokens       int         NOT NULL,
    output_tokens      int         NOT NULL,
    cache_read_tokens  int         NOT NULL,
    cache_write_tokens int         NOT NULL,
    started_at         timestamptz NOT NULL,
    finished_at        timestamptz NOT NULL,
    user_name          text        NOT NULL
);
CREATE INDEX composer_runs_campaign ON composer_runs (campaign_id, started_at);

-- +goose Down
DROP TABLE composer_runs;
DROP TABLE composer_turns;
DROP TABLE composer_conversations;
ALTER TABLE campaigns
    DROP COLUMN compose_runs,
    DROP COLUMN compose_lease_until,
    DROP COLUMN compose_run_id;
