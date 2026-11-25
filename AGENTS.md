# Проект: Katalog — сервис фото-каталогов для малого бизнеса

## Что мы строим

Мультитенантный фотохостинг-витрина (аналог Yupoo для рынка РФ).
Продавец создаёт «магазин», массово загружает фото в альбомы-категории,
подписывает их (название/цена/артикул одним текстовым полем) и получает
публичный URL вида `domain.ru/{slug}`. Покупатель листает каталог с телефона,
ищет по подписям и в один тап уходит в мессенджер продавца
(Telegram/WhatsApp/MAX/VK) с автотекстом «интересует [артикул]».

**Чего в продукте НЕТ и не будет без явного решения:** корзин, онлайн-оплат
товаров, карточек товара с характеристиками, чатов внутри платформы,
конструктора дизайна, Telegram-бота. Фото + подпись = товар. Не усложнять
модель данных.

## Три архитектурные доминанты (проверять каждое решение против них)

1. **Пайплайн загрузки — ядро продукта.** Массовая загрузка с мобильного
   браузера должна работать безупречно: resumable, ретраи, фоновый прогресс.
2. **Экономика отдачи.** 95% трафика — чтение картинок. Покупателю уходят
   ТОЛЬКО деривативы (WebP), никогда — оригиналы. Всё кешируется CDN
   как immutable.
3. **Read-heavy.** Горячий путь покупателя не должен трогать Postgres:
   SSR/ISR + CDN + Redis-счётчики.

## Стек (зафиксирован, не менять без обсуждения)

- **Backend:** Go 1.22+, chi (router), pgx + sqlc (без ORM), asynq (очередь
  поверх Redis), govips (libvips) для изображений, slog для логов.
- **API:** REST `/api/v1/...`, API-first, OpenAPI-спека в репозитории —
  источник правды для контрактов. Клиентские типы генерируются из неё (orval).
- **Кабинет продавца:** React SPA — Vite + TypeScript + TanStack Query +
  TanStack Router + Tailwind. Загрузка: Uppy + tus.
- **Витрина:** Next.js (App Router) + TypeScript, SSR/ISR, ревалидация
  по вебхуку от Go. НЕ использовать next/image (свои деривативы, `<img srcset>`).
- **БД:** PostgreSQL 16. FTS с русской конфигурацией + pg_trgm для поиска
  по подписям. Миграции: goose.
- **Кеш/очередь:** Redis (streams через asynq; сессии; rate-limit; счётчики
  просмотров).
- **Хранилище:** S3-совместимое. Локально/тесты — MinIO. Ключи:
  `orig/{shop_id}/{photo_id}`, `drv/{shop_id}/{photo_id}/{name}.webp`,
  где name — small/medium/large.
- **Инфраструктура:** docker-compose (api, worker, storefront, cabinet-static,
  postgres, redis, minio, caddy). Caddy = reverse-proxy + TLS.
- **Маршрутизация:** `/{slug}` и публичное → Next; `/app/*` → статика
  кабинета; `/api/*` → Go.

## Структура репозитория (монорепо)

backend/ # Go: cmd/api, cmd/worker, internal/{...} frontend/ cabinet/ # Vite SPA storefront/ # Next.js deploy/ # docker-compose.yml, Caddyfile, конфиги api/openapi.yaml # контракт migrations/

## Пайплайн изображений (инвариант)

1. Клиент запрашивает pre-signed URL → грузит НАПРЯМУЮ в S3 (не через API).
2. `POST /photos/confirm` → задача в asynq.
3. Воркер: скачать оригинал → валидация magic bytes (только jpeg/png/webp/heic,
   SVG ЗАПРЕЩЁН) → лимит разрешения ДО декодирования (декомпрессионные бомбы)
   → EXIF: применить ориентацию, затем ПОЛНОСТЬЮ вычистить (геометки!) →
   деривативы: small ~500px, medium ~800px, large ~1600px, WebP →
   pHash → метаданные в PG, статус ready.
4. Статусы фото: uploading → processing → ready | failed | blocked.

## Схема данных (ядро; полная — в migrations/)

users(id uuid, email citext?, password_hash, tg_user_id?)
shops(id, owner_id→users, slug citext unique, name, description, contacts jsonb,
      settings jsonb, status enum, plan enum, storage_used bigint)
albums(id, shop_id, parent_id? — max 2 уровня, title, cover_photo_id?,
       sort_order, is_hidden, password_hash?, photo_count)
photos(id — он же ключ S3, album_id, shop_id, caption, caption_tsv generated,
       status enum, orig_size, width, height, phash bigint, source enum, sort_order)
lead_clicks(shop_id, photo_id?, channel enum, visitor_hash, created_at)
daily_stats(shop_id, date, album_id?, views, unique_visitors, lead_clicks)
subscriptions(...), complaints(...) — см. миграции.

Slug: зарезервировать системные слова (admin, api, app, www, static и т.д.).

## Безопасность (обязательные инварианты)

- Тенант-изоляция: каждый handler кабинета проверяет владение ресурсом
  через shop_id из сессии. На КАЖДЫЙ приватный эндпоинт — тест
  «чужой ресурс → 404/403».
- Публичные read-эндпоинты (`/api/v1/public/...`) — отдельные от приватных,
  без утечки полей (email, storage_used, статусы модерации наружу не отдаются).
- UUID везде, никаких последовательных id наружу.
- Rate-limit на публичные страницы и на auth (Redis).
- Контент отдаётся с отдельного CDN-домена, не с домена приложения.
- Пароли: argon2id. Сессии: httpOnly cookie, хранение в Redis.

## Бюджеты производительности (проверяются в приёмке)

- Витрина: JS ≤ 100 КБ gzip на страницу, LCP < 2.5s на mid-range Android,
  p95 SSR < 200 мс.
- Обработка пачки 300 фото: видимый прогресс, первые ready < 60 сек.
- Просмотры инкрементятся в Redis, в PG — только ночная агрегация
  в daily_stats. Никаких записей в PG на GET витрины.

## Конвенции кода

- Go: стандартный project layout, ошибки оборачивать с контекстом,
  таблица-driven тесты, интеграционные тесты через testcontainers
  (postgres, minio, redis).
- SQL только через sqlc; сырые запросы в internal/db/queries/*.sql.
- Фронты изолированы; общий код — ТОЛЬКО типы из OpenAPI.
- Коммиты: conventional commits. Каждая фича = миграция + запросы sqlc +
  handler + тест + (если публичный контракт) обновление openapi.yaml.
- Все секреты через env, .env.example поддерживать актуальным.

## Definition of Done для любой задачи

1. `docker compose up` работает с нуля на чистой машине.
2. Тесты зелёные (`make test` гоняет unit + integration).
3. Линтеры: golangci-lint, eslint, tsc --noEmit.
4. openapi.yaml синхронизирован с реальными handlers.
5. Нет TODO без issue-ссылки.