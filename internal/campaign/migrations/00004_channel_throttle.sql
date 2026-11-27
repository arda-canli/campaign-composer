-- +goose Up
-- One row per channel: the whole system's send rate on that channel (S1) and
-- its pause after a 429. next_slot is the earliest moment the next message may
-- go out; paused_until is when the channel may send again. Both start at
-- -infinity, meaning "no constraint". See internal/campaign/pacer.
--
-- Every send updates one of the two rows, so the table keeps free space on its
-- page: the new row version then stays on the same page (a HOT update) and no
-- index is touched.
CREATE TABLE channel_throttle (
    channel      text        PRIMARY KEY CHECK (channel IN ('sms', 'email')),
    next_slot    timestamptz NOT NULL DEFAULT '-infinity',
    paused_until timestamptz NOT NULL DEFAULT '-infinity'
) WITH (fillfactor = 50);

INSERT INTO channel_throttle (channel) VALUES ('sms'), ('email');

-- +goose Down
DROP TABLE channel_throttle;
