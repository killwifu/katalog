package rediscache

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

type AlbumAccess struct{ Client *redis.Client }

func (a AlbumAccess) Fingerprint(ctx context.Context, token string) (string, error) {
	return a.Client.Get(ctx, "albumunlock:"+token).Result()
}

func (a AlbumAccess) Save(ctx context.Context, token, fingerprint string, ttl time.Duration) error {
	return a.Client.Set(ctx, "albumunlock:"+token, fingerprint, ttl).Err()
}

func (a AlbumAccess) FailureCount(ctx context.Context, albumID uuid.UUID, ip string) int64 {
	count, _ := a.Client.Get(ctx, albumFailureKey(albumID, ip)).Int64()
	return count
}

func (a AlbumAccess) RecordFailure(ctx context.Context, albumID uuid.UUID, ip string, ttl time.Duration) int64 {
	key := albumFailureKey(albumID, ip)
	count, err := a.Client.Incr(ctx, key).Result()
	if err == nil {
		a.Client.Expire(ctx, key, ttl)
	}
	return count
}

func (a AlbumAccess) FailureTTL(ctx context.Context, albumID uuid.UUID, ip string) (time.Duration, error) {
	return a.Client.TTL(ctx, albumFailureKey(albumID, ip)).Result()
}

func (a AlbumAccess) ClearFailures(ctx context.Context, albumID uuid.UUID, ip string) {
	a.Client.Del(ctx, albumFailureKey(albumID, ip))
}

func albumFailureKey(albumID uuid.UUID, ip string) string {
	return "albumfail:" + albumID.String() + ":" + ip
}
