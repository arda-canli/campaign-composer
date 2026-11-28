-- +goose Up
-- Scheduled sending (D-023). A scheduled campaign has been signed off but is
-- not materialised: its audience is built when send_at arrives, so consent and
-- membership are judged at send time (A2).
--
-- schedule_id names one scheduling. The materialise jobs carry it, which lets
-- a job that fires after an unschedule (and perhaps a new schedule) recognise
-- itself as stale. It also keeps River's unique-by-args from swallowing a
-- re-schedule. Both columns are null on every campaign that is not scheduled
-- (and stay set while approving, so the second channel's job can tell it
-- belongs to the schedule that was promoted).
ALTER TABLE campaigns
    ADD COLUMN send_at     timestamptz,
    ADD COLUMN schedule_id uuid;

ALTER TABLE campaigns DROP CONSTRAINT campaigns_status_check;
ALTER TABLE campaigns ADD CONSTRAINT campaigns_status_check
    CHECK (status IN ('draft', 'scheduled', 'approving', 'sending', 'completed', 'failed'));

-- +goose Down
UPDATE campaigns SET status = 'draft' WHERE status = 'scheduled';
ALTER TABLE campaigns DROP CONSTRAINT campaigns_status_check;
ALTER TABLE campaigns ADD CONSTRAINT campaigns_status_check
    CHECK (status IN ('draft', 'approving', 'sending', 'completed', 'failed'));
ALTER TABLE campaigns
    DROP COLUMN schedule_id,
    DROP COLUMN send_at;
