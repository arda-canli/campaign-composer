-- +goose Up
-- The audience counted when a campaign was scheduled. The audience column is
-- replaced by a fresh count when the campaign starts; this one keeps the
-- estimate, so the report can show both. Null for a campaign never scheduled.
ALTER TABLE campaigns
    ADD COLUMN scheduled_audience jsonb;

-- +goose Down
ALTER TABLE campaigns
    DROP COLUMN scheduled_audience;
