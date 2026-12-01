package tasks

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/hibiken/asynq"
)

type Uploads struct {
	Client *asynq.Client
}

// EnqueueConfirmedPhoto recovers a missing delivery without replacing a task
// already in the queue.
func (q Uploads) EnqueueConfirmedPhoto(ctx context.Context, id uuid.UUID) error {
	task, err := NewPhotoProcess(id)
	if err != nil {
		return err
	}
	_, err = q.Client.EnqueueContext(ctx, task, asynq.TaskID("confirm:"+id.String()))
	if errors.Is(err, asynq.ErrTaskIDConflict) {
		return nil
	}
	return err
}

func (q Uploads) EnqueueLogo(ctx context.Context, shopID, logoID uuid.UUID) error {
	task, err := NewShopLogo(shopID, logoID)
	if err != nil {
		return err
	}
	_, err = q.Client.EnqueueContext(ctx, task)
	return err
}
