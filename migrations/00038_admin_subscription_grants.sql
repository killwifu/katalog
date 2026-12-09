-- +goose Up
ALTER TABLE shops ADD COLUMN admin_granted boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE shops DROP COLUMN admin_granted;
