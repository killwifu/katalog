// Package rediscache adapts Redis data used by the application.
package rediscache

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"katalog/backend/internal/application/jobs"
)

type Jobs struct {
	Client *redis.Client
}

// The storefront route /t writes views:{date}:{shop_id}:{album_id|-} and
// uv:{date}:{shop_id}. Dates in both key formats are UTC.
func (s Jobs) ScanViews(ctx context.Context, date string, log *slog.Logger, visit func(jobs.ViewCount)) error {
	iter := s.Client.Scan(ctx, 0, "views:"+date+":*", 500).Iterator()
	for iter.Next(ctx) {
		key := iter.Val()
		parts := strings.Split(key, ":")
		if len(parts) != 4 {
			log.Warn("skip malformed views key", "key", key)
			continue
		}
		shopID, err := uuid.Parse(parts[2])
		if err != nil {
			log.Warn("skip views key with bad shop id", "key", key)
			continue
		}
		var albumID uuid.NullUUID
		if parts[3] != "-" {
			id, err := uuid.Parse(parts[3])
			if err != nil {
				log.Warn("skip views key with bad album id", "key", key)
				continue
			}
			albumID = uuid.NullUUID{UUID: id, Valid: true}
		}
		raw, err := s.Client.Get(ctx, key).Result()
		if err != nil {
			return fmt.Errorf("get %s: %w", key, err)
		}
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			log.Warn("skip non-numeric views key", "key", key)
			continue
		}
		visit(jobs.ViewCount{ShopID: shopID, AlbumID: albumID, Views: n, Key: key})
	}
	if err := iter.Err(); err != nil {
		return fmt.Errorf("scan views keys: %w", err)
	}
	return nil
}

func uniqueKey(date string, shopID uuid.UUID) string {
	return "uv:" + date + ":" + shopID.String()
}

func (s Jobs) UniqueVisitors(ctx context.Context, date string, shopID uuid.UUID) (int64, error) {
	return s.Client.PFCount(ctx, uniqueKey(date, shopID)).Result()
}

func (s Jobs) DeleteAggregated(ctx context.Context, date string, views []string, shops []uuid.UUID) error {
	for _, shopID := range shops {
		views = append(views, uniqueKey(date, shopID))
	}
	if len(views) == 0 {
		return nil
	}
	return s.Client.Del(ctx, views...).Err()
}

func logoFailKey(id uuid.UUID) string { return "logofail:" + id.String() }

type LogoFailures struct{ Client *redis.Client }

func (s LogoFailures) MarkLogoFailure(ctx context.Context, id uuid.UUID, reason string, ttl time.Duration) error {
	return s.Client.Set(ctx, logoFailKey(id), reason, ttl).Err()
}

func (s LogoFailures) LogoFailure(ctx context.Context, id uuid.UUID) (string, bool, error) {
	reason, err := s.Client.Get(ctx, logoFailKey(id)).Result()
	if errors.Is(err, redis.Nil) {
		return "", false, nil
	}
	return reason, err == nil, err
}
