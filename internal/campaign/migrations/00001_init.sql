-- +goose Up
-- Placeholder for the campaign API and send workers (and, later, River): it gives the database a migration history from day
-- one and lets the connect, migrate and ready path run end to end. The real
-- tables arrive with the tasks that own them.
CREATE TABLE schema_info (
    service    text        PRIMARY KEY,
    created_at timestamptz NOT NULL DEFAULT now()
);
INSERT INTO schema_info (service) VALUES ('campaign');

-- +goose Down
DROP TABLE schema_info;
