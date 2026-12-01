package jobs

import (
	"context"
	"fmt"

	"katalog/backend/internal/notification"
)

// EmailSend — отправка транзакционного письма через настроенный
// провайдер (SMTP или лог). Ошибки провайдера ретраятся asynq.
func (p *Service) EmailSend(ctx context.Context, message notification.Message) error {
	if err := p.Mail.Send(ctx, message); err != nil {
		return fmt.Errorf("send email: %w", err)
	}
	return nil
}
