-- +goose Up
ALTER TABLE users ADD COLUMN registration_consents jsonb;

-- +goose Down
ALTER TABLE users DROP COLUMN registration_consents;
