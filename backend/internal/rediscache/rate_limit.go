package rediscache

import (
	"context"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

type RateLimits struct {
	Client *redis.Client
}

func (s RateLimits) Increment(ctx context.Context, bucket, client string, now time.Time) (int64, error) {
	key := fmt.Sprintf("rl:%s:%s:%d", bucket, client, now.Unix()/60)
	count, err := s.Client.Incr(ctx, key).Result()
	if err == nil && count == 1 {
		s.Client.Expire(ctx, key, time.Minute)
	}
	return count, err
}

func (s RateLimits) Ping(ctx context.Context) error { return s.Client.Ping(ctx).Err() }
