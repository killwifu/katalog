package rediscache

import (
	"context"

	"github.com/redis/go-redis/v9"
)

const (
	presentationClicks   = "presentation:pro20:clicks"
	presentationVisitors = "presentation:pro20:visitors"
)

type Presentation struct{ Client *redis.Client }

func (p Presentation) Record(ctx context.Context, firstVisit bool) error {
	pipe := p.Client.TxPipeline()
	pipe.Incr(ctx, presentationClicks)
	if firstVisit {
		pipe.Incr(ctx, presentationVisitors)
	}
	_, err := pipe.Exec(ctx)
	return err
}

func (p Presentation) Counts(ctx context.Context) (clicks, visitors int64, err error) {
	pipe := p.Client.TxPipeline()
	total := pipe.Get(ctx, presentationClicks)
	unique := pipe.Get(ctx, presentationVisitors)
	if _, err = pipe.Exec(ctx); err != nil && err != redis.Nil {
		return 0, 0, err
	}
	if clicks, err = total.Int64(); err != nil && err != redis.Nil {
		return 0, 0, err
	}
	if visitors, err = unique.Int64(); err != nil && err != redis.Nil {
		return 0, 0, err
	}
	return clicks, visitors, nil
}
