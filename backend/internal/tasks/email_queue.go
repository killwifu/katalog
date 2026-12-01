package tasks

import (
	"context"
	"fmt"

	"github.com/hibiken/asynq"

	"katalog/backend/internal/notification"
)

type EmailQueue struct{ Client *asynq.Client }

func (q EmailQueue) Send(ctx context.Context, msg notification.Message) error {
	if msg.To == "" {
		return nil
	}
	task, err := NewEmailSend(msg.To, msg.Subject, msg.Text, msg.HTML)
	if err != nil {
		return fmt.Errorf("build email task: %w", err)
	}
	_, err = q.Client.EnqueueContext(ctx, task)
	return err
}
