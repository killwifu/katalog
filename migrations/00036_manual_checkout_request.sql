-- +goose Up
ALTER TABLE payments ADD COLUMN checkout_request bytea;

-- +goose Down
ALTER TABLE payments DROP COLUMN checkout_request;
