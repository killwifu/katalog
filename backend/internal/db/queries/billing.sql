-- Подписки, платежи ЮKassa и биллинговый жизненный цикл магазинов.

-- name: GetSubscriptionByShop :one
SELECT * FROM subscriptions
WHERE shop_id = $1;

-- name: LockShopBilling :exec
SELECT pg_advisory_xact_lock(hashtextextended(sqlc.arg(shop_id)::uuid::text, 1));

-- Тот же замок между коммитом отметки отправки и запросом к провайдеру.
-- name: LockShopBillingSession :exec
SELECT pg_advisory_lock(hashtextextended(sqlc.arg(shop_id)::uuid::text, 1));

-- name: UnlockShopBillingSession :exec
SELECT pg_advisory_unlock(hashtextextended(sqlc.arg(shop_id)::uuid::text, 1));

-- Старая рекуррентная попытка также не должна создавать платёж
-- после начала ручной оплаты.
-- name: CheckRenewalAuthorization :one
SELECT NOT s.auto_renew_disabled AND NOT EXISTS (
    SELECT 1 FROM payments p
    WHERE p.shop_id = s.shop_id AND NOT p.recurring
      AND ((p.status = 'succeeded' AND p.updated_at > sqlc.arg(renewal_created_at))
        OR (p.status = 'pending'
            AND (p.provider_payment_id IS NOT NULL OR p.created_at >= sqlc.arg(unbound_cutoff))))
) AS authorized
FROM subscriptions s WHERE s.shop_id = sqlc.arg(shop_id);

-- Успешная оплата: подписка создаётся или переписывается целиком — сроки
-- и тариф считает settlePaymentSucceeded (в транзакции, под блокировкой
-- платежа), запрос только сохраняет. Запланированный переход ниже
-- снимается: оплата и есть выбор тарифа.
-- name: UpsertSubscriptionPaid :one
INSERT INTO subscriptions (shop_id, plan, period, status, period_start, period_end, payment_method_id, auto_renew_disabled)
VALUES ($1, $2, $3, 'active', $4, $5, $6, NOT sqlc.arg(recurring)::boolean)
ON CONFLICT (shop_id) DO UPDATE SET
    plan              = EXCLUDED.plan,
    period            = EXCLUDED.period,
    status            = CASE WHEN sqlc.arg(recurring)::boolean AND subscriptions.auto_renew_disabled
                            THEN 'canceled'::subscription_status ELSE 'active'::subscription_status END,
    auto_renew_disabled = EXCLUDED.auto_renew_disabled OR subscriptions.auto_renew_disabled,
    period_start      = EXCLUDED.period_start,
    period_end        = EXCLUDED.period_end,
    payment_method_id = CASE
        WHEN EXCLUDED.auto_renew_disabled THEN NULL
        WHEN subscriptions.auto_renew_disabled THEN subscriptions.payment_method_id
        ELSE coalesce(EXCLUDED.payment_method_id, subscriptions.payment_method_id)
    END,
    next_plan         = NULL,
    next_period       = NULL,
    updated_at        = now()
RETURNING *;

-- Отмена автопродления: подписка живёт до конца оплаченного периода,
-- запланированный переход ниже тоже отменяется — дальше будет Бесплатный.
-- name: CancelSubscription :execrows
UPDATE subscriptions
SET status = CASE WHEN status = 'active' THEN 'canceled'::subscription_status ELSE status END,
    auto_renew_disabled = true, next_plan = NULL, next_period = NULL, updated_at = now()
WHERE shop_id = $1 AND NOT auto_renew_disabled;

-- name: CancelUndispatchedRenewals :exec
UPDATE payments
SET status = 'canceled', checkout_request = NULL, updated_at = now()
WHERE shop_id = $1 AND recurring AND status = 'pending'
  AND NOT renewal_dispatched AND provider_payment_id IS NULL;

-- Включить автопродление обратно — без оплаты, пока период не кончился
-- и есть сохранённый способ оплаты.
-- name: ResumeSubscription :execrows
UPDATE subscriptions
SET status = 'active', auto_renew_disabled = false, updated_at = now()
WHERE shop_id = $1 AND status = 'canceled' AND period_end > now()
  AND payment_method_id IS NOT NULL;

-- Переход ниже — с конца оплаченного периода: применяется при очередном
-- автосписании. Автопродление включается, если есть чем платить.
-- name: ScheduleSubscriptionChange :execrows
UPDATE subscriptions
SET next_plan   = sqlc.arg(next_plan)::shop_plan,
    next_period = sqlc.arg(next_period)::billing_period,
    status      = CASE WHEN payment_method_id IS NOT NULL THEN 'active'::subscription_status ELSE status END,
    auto_renew_disabled = payment_method_id IS NULL AND auto_renew_disabled,
    updated_at  = now()
WHERE shop_id = $1 AND status IN ('active', 'canceled') AND period_end > now();

-- name: CreatePayment :one
INSERT INTO payments (id, shop_id, plan, amount, currency, recurring, period, kind, from_plan, period_end, checkout_request)
VALUES (coalesce(sqlc.narg(id)::uuid, gen_random_uuid()), $1, $2, $3, $4, $5, $6, $7, $8, $9,
        sqlc.narg(checkout_request))
RETURNING *;

-- name: CreateManualPayment :one
INSERT INTO payments (id, shop_id, plan, amount, currency, period, kind, from_plan, period_end, checkout_request)
VALUES ($1, $2, $3, $4, 'RUB', $5, $6, $7, $8, $9)
RETURNING *;

-- name: GetPendingCheckout :one
SELECT * FROM payments
WHERE shop_id = $1 AND status = 'pending'
  AND (provider_payment_id IS NOT NULL OR (recurring AND (checkout_request IS NOT NULL OR renewal_dispatched))
       OR created_at >= sqlc.arg(unbound_cutoff))
ORDER BY recurring DESC, (provider_payment_id IS NOT NULL) DESC, created_at DESC, id DESC
LIMIT 1;

-- name: BindManualPaymentProvider :execrows
UPDATE payments
SET provider_payment_id = $2, checkout_request = NULL, updated_at = now()
WHERE id = $1 AND NOT recurring AND status = 'pending'
  AND (provider_payment_id IS NULL OR provider_payment_id = $2);

-- name: CancelUnboundPayment :execrows
UPDATE payments
SET status = 'canceled', checkout_request = NULL, updated_at = now()
WHERE id = $1 AND status = 'pending' AND provider_payment_id IS NULL;

-- Срок, за который заплачено, — для истории платежей.
-- name: SetPaymentPeriod :exec
UPDATE payments
SET period_start = $2, period_end = $3, updated_at = now()
WHERE id = $1;

-- Старая инсталляция могла создать обе оплаты. Определяем, оплачен ли
-- текущий период встречным платежом после расчёта ещё открытой попытки.
-- name: HasOverlappingMonthlyOrAnnualPayment :one
SELECT EXISTS (
    SELECT 1 FROM payments p
    WHERE p.shop_id = sqlc.arg(shop_id) AND p.status = 'succeeded'
      AND p.period_end = sqlc.arg(current_period_end) AND p.updated_at > sqlc.arg(checkout_created_at)
      AND ((sqlc.arg(recurring)::boolean AND NOT p.recurring AND p.kind = 'switch')
        OR (NOT sqlc.arg(recurring)::boolean AND p.recurring AND p.period = 'month'))
);

-- name: HasFirstStandardMonthPayment :one
SELECT EXISTS (
    SELECT 1 FROM payments
    WHERE shop_id = $1 AND period_start = $2 AND period_end = $3 AND amount = $4
      AND plan = 'standard' AND period = 'month' AND kind = 'period' AND status = 'succeeded' AND NOT recurring
);

-- История платежей: новые сверху, незавершённые не показываются.
-- name: ListPayments :many
SELECT * FROM payments
WHERE shop_id = $1 AND status <> 'pending'
ORDER BY created_at DESC
LIMIT 100;

-- Последняя оплата, начатая продавцом (не автосписание), — для плашки
-- «Оплата не прошла».
-- name: LastManualPayment :one
SELECT * FROM payments
WHERE shop_id = $1 AND NOT recurring AND status <> 'pending'
ORDER BY created_at DESC
LIMIT 1;

-- name: SetPaymentProvider :exec
UPDATE payments
SET provider_payment_id = $2, checkout_request = NULL, updated_at = now()
WHERE id = $1 AND (provider_payment_id IS NULL OR provider_payment_id = $2);

-- name: MarkRenewalDispatched :execrows
UPDATE payments
SET renewal_dispatched = true, updated_at = now()
WHERE id = $1 AND recurring AND status = 'pending' AND provider_payment_id IS NULL;

-- name: GetPaymentByID :one
SELECT * FROM payments WHERE id = $1;

-- У успешного рекуррентного списания ответ от провайдера мог потеряться
-- до привязки id. После прямой проверки у провайдера привязываем id ровно
-- раз; старую запись canceled открываем только при подтверждённой оплате.
-- name: BindVerifiedRecurringPayment :execrows
UPDATE payments
SET provider_payment_id = sqlc.arg(provider_payment_id),
    status = CASE WHEN sqlc.arg(succeeded)::boolean THEN 'pending'::payment_status ELSE status END,
    checkout_request = NULL,
    updated_at = now()
WHERE id = sqlc.arg(id) AND shop_id = sqlc.arg(shop_id)
  AND amount = sqlc.arg(amount) AND currency = sqlc.arg(currency)
  AND recurring AND provider_payment_id IS NULL AND status IN ('pending', 'canceled');

-- name: GetPaymentByProviderID :one
SELECT * FROM payments
WHERE provider_payment_id = $1;

-- Идемпотентность вебхука: перевод из pending срабатывает ровно один раз,
-- повторная доставка события не находит строку и становится no-op.
-- name: SettlePayment :one
UPDATE payments
SET status = $2, updated_at = now()
WHERE provider_payment_id = $1 AND status = 'pending'
RETURNING *;

-- name: SetShopPlanPeriod :exec
UPDATE shops
SET plan = $2, billing_state = 'ok', paid_until = $3, admin_granted = $4, updated_at = now()
WHERE id = $1;

-- Лимит фото тарифа: слот занимают все фото, кроме failed.
-- name: CountShopPhotos :one
SELECT count(*) FROM photos
WHERE shop_id = $1 AND status != 'failed' AND deleted_at IS NULL;

-- name: HasUsedTrial :one
SELECT trial_used FROM users WHERE id = $1;

-- name: ClaimAccountTrial :execrows
UPDATE users SET trial_used = true WHERE id = $1 AND NOT trial_used;

-- Пробный «Про» на 7 дней. Право аккаунта на пробный период резервируется
-- в той же транзакции, что и включение тарифа на магазине.
-- name: StartTrial :execrows
UPDATE shops
SET plan = 'pro', paid_until = now() + interval '7 days',
    trial_ends_at = now() + interval '7 days', updated_at = now()
WHERE shops.id = $1 AND shops.plan = 'free' AND shops.trial_ends_at IS NULL
  AND NOT EXISTS (SELECT 1 FROM subscriptions s WHERE s.shop_id = shops.id);

-- Окончание оплаты или пробного периода: аккаунт переходит на Бесплатный,
-- витрина работает, контент остаётся.
-- name: ExpirePaidShops :many
UPDATE shops
SET plan = 'free', paid_until = NULL, admin_granted = false, updated_at = now()
WHERE plan <> 'free' AND paid_until IS NOT NULL AND paid_until < now()
RETURNING id, slug, name, owner_id;

-- name: ExpireSubscriptions :exec
UPDATE subscriptions
SET status = 'expired', next_plan = NULL, next_period = NULL, updated_at = now()
WHERE period_end < now() AND status IN ('active', 'past_due', 'canceled');

-- Рекуррентные списания: активные подписки с сохранённым способом оплаты,
-- истекающие в ближайшие сутки. Одна попытка на период: если автосписание
-- не прошло, повторов нет — тариф заканчивается (макет 18 · «История
-- платежей»). Прошедшее списание сдвигает period_end, и окно уезжает вперёд.
-- name: ListSubscriptionsToRenew :many
SELECT s.* FROM subscriptions s
WHERE (sqlc.narg(shop_id)::uuid IS NULL OR s.shop_id = sqlc.narg(shop_id)::uuid)
  AND s.status = 'active'
  AND NOT s.auto_renew_disabled
  AND s.payment_method_id IS NOT NULL
  AND s.period_end < now() + interval '1 day'
  AND s.period_end > now()
  AND NOT EXISTS (
      SELECT 1 FROM payments p
      WHERE p.shop_id = s.shop_id
        AND ((p.recurring AND p.created_at > s.period_end - interval '1 day')
          OR (p.status = 'pending' AND
              (p.provider_payment_id IS NOT NULL OR
               (p.recurring AND (p.checkout_request IS NOT NULL OR p.renewal_dispatched))
               OR p.created_at >= sqlc.arg(unbound_cutoff))))
  );

-- Платежи с истекающим окном безопасного повтора проверяем первыми.
-- Остальные идут по времени последней проверки, чтобы открытая оплата
-- не удерживала место в каждой пачке.
-- name: ListStuckPayments :many
SELECT p.id, p.shop_id, p.provider_payment_id, p.created_at, p.recurring, p.checkout_request, p.amount, p.currency
FROM payments p
WHERE p.status = 'pending'
  AND p.created_at < now() - make_interval(mins => sqlc.arg(older_than_minutes)::int)
  AND (p.provider_payment_id IS NOT NULL OR p.checkout_request IS NULL
       OR (p.recurring AND (NOT p.renewal_dispatched OR p.created_at > sqlc.arg(recurring_retry_after)))
       OR (NOT p.recurring AND p.created_at < sqlc.arg(manual_orphan_before)))
ORDER BY (p.recurring AND p.provider_payment_id IS NULL AND p.checkout_request IS NOT NULL
          AND p.created_at > sqlc.arg(recurring_retry_after)
          AND p.created_at <= sqlc.arg(recurring_retry_after) + interval '2 hours'
          AND EXISTS (SELECT 1 FROM subscriptions s WHERE s.shop_id = p.shop_id AND NOT s.auto_renew_disabled)
         ) DESC, p.updated_at, p.created_at, p.id
LIMIT 100;

-- name: MarkPaymentReconcileChecked :exec
UPDATE payments SET updated_at = now() WHERE id = $1 AND status = 'pending';

-- Приближение к лимиту хранилища: письмо шлём один раз при переходе через
-- порог, поэтому отбираем только тех, кто ещё не предупреждён сегодня.
-- name: ShopsNearStorageLimit :many
SELECT s.id, s.name, s.slug, s.storage_used, u.email
FROM shops s
JOIN users u ON u.id = s.owner_id
WHERE s.status = 'active'
  AND u.email IS NOT NULL
  AND s.storage_used >= ($1::bigint * 9 / 10)
  AND s.storage_used < $1::bigint;

-- Что лежит в «Удаленном»: фото и их объём — для блока заполненности.
-- name: TrashUsage :one
SELECT count(*)::bigint AS photos,
       coalesce(sum(orig_size + drv_size), 0)::bigint AS bytes
FROM photos
WHERE shop_id = $1 AND deleted_at IS NOT NULL;
