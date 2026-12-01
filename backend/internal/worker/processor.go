// Package worker adapts asynq deliveries to application jobs.
package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/hibiken/asynq"

	"katalog/backend/internal/application/jobs"
	"katalog/backend/internal/notification"
	"katalog/backend/internal/tasks"
)

type Processor struct {
	Jobs *jobs.Service
}

func decode[T any](t *asynq.Task) (T, error) {
	var payload T
	if err := json.Unmarshal(t.Payload(), &payload); err != nil {
		return payload, fmt.Errorf("unmarshal payload: %v: %w", err, asynq.SkipRetry)
	}
	return payload, nil
}

type permanentError struct{ error }

func (e permanentError) Unwrap() error        { return e.error }
func (e permanentError) Is(target error) bool { return target == asynq.SkipRetry }

func retryResult(err error) error {
	if errors.Is(err, jobs.ErrPermanent) {
		return permanentError{err}
	}
	return err
}

func (p *Processor) HandlePhotoProcess(ctx context.Context, t *asynq.Task) error {
	payload, err := decode[tasks.PhotoProcessPayload](t)
	if err != nil {
		return err
	}
	return retryResult(p.Jobs.PhotoProcess(ctx, payload.PhotoID))
}

func (p *Processor) HandleShopLogo(ctx context.Context, t *asynq.Task) error {
	payload, err := decode[tasks.ShopLogoPayload](t)
	if err != nil {
		return err
	}
	return retryResult(p.Jobs.ShopLogo(ctx, payload.ShopID, payload.LogoID))
}

func (p *Processor) HandleAlbumRewatermark(ctx context.Context, t *asynq.Task) error {
	payload, err := decode[tasks.AlbumRewatermarkPayload](t)
	if err != nil {
		return err
	}
	return retryResult(p.Jobs.AlbumRewatermark(ctx, payload.AlbumID))
}

func (p *Processor) HandleStatsAggregate(ctx context.Context, t *asynq.Task) error {
	payload, err := decode[tasks.StatsAggregatePayload](t)
	if err != nil {
		return err
	}
	return retryResult(p.Jobs.StatsAggregate(ctx, payload.Date))
}

func (p *Processor) HandleStatsDigest(ctx context.Context, t *asynq.Task) error {
	payload, err := decode[tasks.StatsDigestPayload](t)
	if err != nil {
		return err
	}
	return retryResult(p.Jobs.StatsDigest(ctx, payload.Month))
}

func (p *Processor) HandleTrafficAlert(ctx context.Context, t *asynq.Task) error {
	if !p.Jobs.TrafficAlertsEnabled() {
		return nil
	}
	payload, err := decode[tasks.TrafficAlertPayload](t)
	if err != nil {
		return err
	}
	return retryResult(p.Jobs.TrafficAlert(ctx, payload.Date))
}

func (p *Processor) HandleEmailSend(ctx context.Context, t *asynq.Task) error {
	payload, err := decode[tasks.EmailSendPayload](t)
	if err != nil {
		return err
	}
	return p.Jobs.EmailSend(ctx, notification.Message(payload))
}

func (p *Processor) HandleStoragePurge(ctx context.Context, t *asynq.Task) error {
	payload, err := decode[tasks.StoragePurgePayload](t)
	if err != nil {
		return err
	}
	return p.Jobs.StoragePurge(ctx, payload.ShopID, payload.PhotoIDs)
}

func (p *Processor) HandleUploadsCleanup(ctx context.Context, _ *asynq.Task) error {
	return p.Jobs.UploadsCleanup(ctx)
}

func (p *Processor) HandleRetentionPurge(ctx context.Context, _ *asynq.Task) error {
	return p.Jobs.RetentionPurge(ctx)
}

func (p *Processor) HandleBillingLifecycle(ctx context.Context, _ *asynq.Task) error {
	return p.Jobs.BillingLifecycle(ctx)
}

func (p *Processor) HandleBillingRenew(ctx context.Context, _ *asynq.Task) error {
	return p.Jobs.BillingRenew(ctx)
}

func (p *Processor) HandleBillingReconcile(ctx context.Context, _ *asynq.Task) error {
	return p.Jobs.BillingReconcile(ctx)
}

func (p *Processor) Register(mux *asynq.ServeMux) {
	mux.HandleFunc(tasks.TypePhotoProcess, p.HandlePhotoProcess)
	mux.HandleFunc(tasks.TypeAlbumRewatermark, p.HandleAlbumRewatermark)
	mux.HandleFunc(tasks.TypeShopLogo, p.HandleShopLogo)
	mux.HandleFunc(tasks.TypeStatsAggregate, p.HandleStatsAggregate)
	mux.HandleFunc(tasks.TypeBillingLifecycle, p.HandleBillingLifecycle)
	mux.HandleFunc(tasks.TypeBillingRenew, p.HandleBillingRenew)
	mux.HandleFunc(tasks.TypeBillingReconcile, p.HandleBillingReconcile)
	mux.HandleFunc(tasks.TypeEmailSend, p.HandleEmailSend)
	mux.HandleFunc(tasks.TypeStatsDigest, p.HandleStatsDigest)
	mux.HandleFunc(tasks.TypeTrafficAlert, p.HandleTrafficAlert)
	mux.HandleFunc(tasks.TypeUploadsCleanup, p.HandleUploadsCleanup)
	mux.HandleFunc(tasks.TypeRetentionPurge, p.HandleRetentionPurge)
	mux.HandleFunc(tasks.TypeStoragePurge, p.HandleStoragePurge)
}
