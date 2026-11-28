-- +goose Up
-- Copy in each recipient's language (D-024). language is the language the
-- primary copy is written in; null means unknown (campaigns from before this
-- migration, which are not backfilled). alt_copy holds the optional copy in
-- the other language as JSON (domain.AltCopy).
ALTER TABLE campaigns
    ADD COLUMN language text CHECK (language IN ('tr', 'en')),
    ADD COLUMN alt_copy jsonb;

-- +goose Down
ALTER TABLE campaigns
    DROP COLUMN alt_copy,
    DROP COLUMN language;
