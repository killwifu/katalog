-- name: CreateShop :one
INSERT INTO shops (owner_id, slug, name, description, contacts, settings)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING *;

-- name: GetShopByID :one
SELECT * FROM shops
WHERE id = $1;

-- Публичная витрина: только активные магазины; suspended по биллингу — скрыты.
-- name: ListShopsByOwner :many
SELECT * FROM shops
WHERE owner_id = $1
ORDER BY created_at;

-- Тенант-изоляция: обновление только владельцем (owner_id из сессии).
-- name: UpdateShop :one
UPDATE shops
SET name        = coalesce(sqlc.narg(name)::text, name),
    description = coalesce(sqlc.narg(description)::text, description),
    contacts    = coalesce(sqlc.narg(contacts)::jsonb, contacts),
    settings    = settings || coalesce(sqlc.narg(settings)::jsonb, '{}'::jsonb),
    contact_publication = CASE
        WHEN sqlc.narg(contact_publication)::jsonb IS NOT NULL THEN sqlc.narg(contact_publication)::jsonb
        WHEN (sqlc.arg(revoke_contact_publication)::boolean
            OR (sqlc.narg(contacts)::jsonb IS NOT NULL AND sqlc.narg(contacts)::jsonb IS DISTINCT FROM contacts))
            AND NOT (contact_publication ? 'revoked_at')
        THEN contact_publication || jsonb_build_object('revoked_at', now())
        ELSE contact_publication
    END,
    updated_at  = now()
WHERE id = sqlc.arg(id) AND owner_id = sqlc.arg(owner_id)
    AND (sqlc.narg(contact_publication)::jsonb IS NULL OR slug = sqlc.arg(expected_slug)::citext)
RETURNING *;

-- Смена адреса — отдельным запросом: она ограничена по частоте и должна
-- отмечать дату, а обычное сохранение настроек этого делать не должно.
-- name: UpdateShopSlug :one
UPDATE shops
SET slug = $3, slug_changed_at = now(), updated_at = now(),
    contact_publication = CASE
        WHEN contact_publication ? 'revoked_at' THEN contact_publication
        ELSE contact_publication || jsonb_build_object('revoked_at', now())
    END
WHERE id = $1 AND owner_id = $2
RETURNING *;

-- name: DeleteShop :execrows
DELETE FROM shops
WHERE id = $1 AND owner_id = $2;

-- Тенант-изоляция: доступ к магазину только владельцем.
-- name: GetShopForOwner :one
SELECT * FROM shops
WHERE id = $1 AND owner_id = $2;

-- name: AddShopStorageUsed :exec
UPDATE shops
SET storage_used = greatest(storage_used + $2, 0), updated_at = now()
WHERE id = $1;

-- Учёт байтов оригинала на confirm: прибавляем, только если помещаемся
-- в лимит тарифа. Проверка и прибавление одним запросом — presign сверяет
-- квоту со счётчиком, в который байты попадают только здесь, так что
-- заказать ссылки заранее и подтвердить их пачкой иначе даёт перебор.
-- Ноль строк означает «не помещается».
-- name: AddShopStorageWithinLimit :one
UPDATE shops
SET storage_used = storage_used + $2, updated_at = now()
WHERE id = $1 AND storage_used + $2 <= $3
RETURNING storage_used;

-- name: CountShopsByOwner :one
SELECT count(*) FROM shops WHERE owner_id = $1;

-- Освобождённый адрес: занять его может только прежний владелец, пока
-- не истёк срок брони.
-- name: ReserveReleasedSlug :exec
INSERT INTO released_slugs (slug, shop_id)
VALUES ($1, $2)
ON CONFLICT (slug) DO UPDATE
SET shop_id = EXCLUDED.shop_id, released_at = now();

-- name: GetSlugReservation :one
SELECT shop_id, released_at FROM released_slugs
WHERE slug = $1 AND released_at > now() - make_interval(days => $2::int);

-- Магазин занял адрес — бронь на него больше не нужна.
-- name: DropSlugReservation :exec
DELETE FROM released_slugs WHERE slug = $1;

-- name: BumpShopMediaRev :exec
UPDATE shops SET media_rev = media_rev + 1 WHERE id = $1;

-- Логотип витрины; NULL — без логотипа.
-- name: SetShopLogo :exec
UPDATE shops
SET logo_id = $2, logo_upload_id = NULL, updated_at = now()
WHERE id = $1;

-- Последний выбранный логотип; действующий остаётся виден до обработки.
-- name: BeginShopLogoUpload :exec
UPDATE shops SET logo_upload_id = $2 WHERE id = $1;

-- Запоздалая задача не возвращает удалённый и не заменяет более новый логотип.
-- name: ApplyShopLogoUpload :execrows
UPDATE shops SET logo_id = $2, logo_upload_id = NULL, updated_at = now()
WHERE id = $1 AND logo_upload_id = $2;

-- name: ClaimPresentationPro :execrows
UPDATE users SET trial_used = true
WHERE id = $1 AND presentation_pro AND NOT trial_used;

-- name: ActivatePresentationPro :one
UPDATE shops
SET plan = 'pro', paid_until = now() + interval '20 days',
    trial_ends_at = now() + interval '20 days', updated_at = now()
WHERE id = $1 AND owner_id = $2 AND plan = 'free' AND trial_ends_at IS NULL
RETURNING *;
