// Package jobworker wires the worker with its CGO image adapter.
package jobworker

import (
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"

	"katalog/backend/internal/application/catalog"
	"katalog/backend/internal/application/jobs"
	"katalog/backend/internal/billing"
	"katalog/backend/internal/config"
	"katalog/backend/internal/imaging"
	"katalog/backend/internal/notification"
	"katalog/backend/internal/payment"
	"katalog/backend/internal/postgres"
	"katalog/backend/internal/rediscache"
	"katalog/backend/internal/storage"
	"katalog/backend/internal/worker"
)

type Dependencies struct {
	Postgres *pgxpool.Pool
	Redis    *redis.Client
	Storage  *storage.Client
	Notifier catalog.Notifier
	Payments payment.Gateway
	Mail     notification.Sender
	Log      *slog.Logger
}

func (d Dependencies) Build(cfg config.Config) *worker.Processor {
	repo := postgres.NewJobs(d.Postgres)
	return &worker.Processor{Jobs: &jobs.Service{
		Media: repo, Renewals: repo, Analytics: repo,
		Views: rediscache.Jobs{Client: d.Redis}, LogoFailures: rediscache.LogoFailures{Client: d.Redis},
		Store: d.Storage, Revalidate: d.Notifier, Billing: d.Payments,
		PaymentEvents: billing.Webhook{BaseURL: cfg.APIInternalURL},
		Cfg:           options(cfg), Images: imaging.Processor{}, Mail: d.Mail, Log: d.Log,
	}}
}
