-- +goose Up
ALTER TABLE subscriptions ADD COLUMN auto_renew_disabled boolean NOT NULL DEFAULT false;

-- До миграции окончание периода стирало признак отмены. Для уже истёкших
-- подписок сохраняем отсутствие автопродления до нового выбора продавца.
UPDATE subscriptions SET auto_renew_disabled = true WHERE status IN ('canceled', 'expired');

ALTER TABLE payments ADD COLUMN renewal_dispatched boolean NOT NULL DEFAULT false;

-- Для уже созданных попыток нельзя доказать, что запрос не ушёл.
UPDATE payments SET renewal_dispatched = true
WHERE recurring AND status = 'pending';

-- +goose Down
ALTER TABLE payments DROP COLUMN renewal_dispatched;
ALTER TABLE subscriptions DROP COLUMN auto_renew_disabled;
