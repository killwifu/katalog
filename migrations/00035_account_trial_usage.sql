-- +goose Up
ALTER TABLE users ADD COLUMN trial_used boolean NOT NULL DEFAULT false;

UPDATE users u
SET trial_used = true
WHERE EXISTS (
    SELECT 1 FROM shops s WHERE s.owner_id = u.id AND s.trial_ends_at IS NOT NULL
);

-- +goose Down
ALTER TABLE users DROP COLUMN trial_used;
