-- +goose Up
ALTER TABLE users ADD COLUMN presentation_pro boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE users DROP COLUMN presentation_pro;
