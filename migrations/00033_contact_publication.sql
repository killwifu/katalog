-- +goose Up
ALTER TABLE shops ADD COLUMN contact_publication jsonb;

-- +goose Down
ALTER TABLE shops DROP COLUMN contact_publication;
