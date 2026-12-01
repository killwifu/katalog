package tasks

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/hibiken/asynq"
)

type StoragePurgeQueue struct{ Client *asynq.Client }

func (q StoragePurgeQueue) PurgeStorage(ctx context.Context, shopID uuid.UUID, photoIDs []uuid.UUID) error {
	task, err := NewStoragePurge(shopID, photoIDs)
	if err != nil {
		return fmt.Errorf("build purge task: %w", err)
	}
	_, err = q.Client.EnqueueContext(ctx, task)
	return err
}
