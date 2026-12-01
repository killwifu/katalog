package tasks

import (
	"context"

	"github.com/google/uuid"
	"github.com/hibiken/asynq"
)

type Catalog struct {
	Client *asynq.Client
}

func (q Catalog) EnqueueRewatermark(ctx context.Context, albumID uuid.UUID) error {
	task, err := NewAlbumRewatermark(albumID)
	if err != nil {
		return err
	}
	_, err = q.Client.EnqueueContext(ctx, task)
	return err
}

func (q Catalog) EnqueueReprocess(ctx context.Context, photoID uuid.UUID) error {
	task, err := NewPhotoProcess(photoID)
	if err != nil {
		return err
	}
	_, err = q.Client.EnqueueContext(ctx, task)
	return err
}
