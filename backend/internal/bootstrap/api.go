// Package bootstrap wires the HTTP server and its use cases.
package bootstrap

import (
	"context"
	"log/slog"

	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"

	"katalog/backend/internal/api"
	"katalog/backend/internal/application/billing"
	"katalog/backend/internal/application/catalog"
	"katalog/backend/internal/application/identity"
	"katalog/backend/internal/application/moderation"
	"katalog/backend/internal/application/storefront"
	"katalog/backend/internal/application/uploads"
	"katalog/backend/internal/auth"
	"katalog/backend/internal/config"
	"katalog/backend/internal/oauth"
	"katalog/backend/internal/payment"
	"katalog/backend/internal/postgres"
	"katalog/backend/internal/rediscache"
	"katalog/backend/internal/storage"
	"katalog/backend/internal/tasks"
)

// API wires production and integration servers identically, using the
// connections and external clients owned by the caller.
type API struct {
	Postgres *pgxpool.Pool
	Redis    *redis.Client
	Storage  *storage.Client
	Queue    *asynq.Client
	Notifier catalog.Notifier
	Payments payment.Gateway
	Log      *slog.Logger
}

func (d API) Build(cfg config.Config) *api.API {
	catalogRepo := postgres.NewCatalog(d.Postgres)
	uploadRepo := postgres.NewUploads(d.Postgres)
	uploadQueue := tasks.Uploads{Client: d.Queue}
	logoFailures := rediscache.LogoFailures{Client: d.Redis}
	catalogQueue := tasks.Catalog{Client: d.Queue}
	cleanup := tasks.StoragePurgeQueue{Client: d.Queue}
	mail := tasks.EmailQueue{Client: d.Queue}
	rateLimits := rediscache.RateLimits{Client: d.Redis}
	identityState := rediscache.NewIdentity(d.Redis, d.Log, cfg.SessionTTL)
	oauthClient := oauth.Client{Providers: cfg.OAuth, SiteURL: cfg.SiteURL}

	return &api.API{
		Cfg: cfg, Log: d.Log, PublicLatency: api.NewHistogram(),
		CountPresentationClick: func(ctx context.Context) error { return d.Redis.Incr(ctx, "presentation:pro20:clicks").Err() },
		PingPostgres:           d.Postgres.Ping, PingRedis: rateLimits.Ping, RateLimits: rateLimits,

		Identity: &identity.Service{
			Repository: postgres.NewIdentity(d.Postgres), Credentials: auth.NewCredentials(),
			Sessions: identityState, Security: identityState, OAuth: oauthClient,
			Mail: mail, Cleanup: cleanup, Notifier: d.Notifier,
			SiteURL: cfg.SiteURL, Log: d.Log, RegistrationPrice: cfg.Billing.Price,
		},
		Shops: &catalog.Shops{
			Repository: catalogRepo, Notifier: d.Notifier, PurgeStorage: cleanup.PurgeStorage,
			SiteURL: cfg.SiteURL, ConsentText: cfg.ContactConsentText, Log: d.Log,
		},
		Albums: &catalog.Albums{
			Repository: catalogRepo, Notifier: d.Notifier,
			HashPassword: auth.HashPassword, EnqueueRender: catalogQueue.EnqueueRewatermark,
		},
		Photos: &catalog.Photos{
			Repository: catalogRepo, Store: d.Storage, Notifier: d.Notifier, StopWords: cfg.StopWords, Log: d.Log,
		},
		Trash:      &catalog.Trash{Repository: catalogRepo, Store: d.Storage, Notifier: d.Notifier, Log: d.Log},
		Categories: &catalog.Categories{Repository: catalogRepo, Notifier: d.Notifier, Log: d.Log},
		Navigation: &catalog.Navigation{Repository: catalogRepo, Notifier: d.Notifier},
		Analytics:  &catalog.Analytics{Repository: catalogRepo},
		Uploads: &uploads.Service{
			Repository: uploadRepo, Store: d.Storage, Queue: uploadQueue,
			Limits: func(plan string) uploads.Limits {
				limits := cfg.Billing.Limits(plan)
				return uploads.Limits{MaxPhotos: limits.MaxPhotos, MaxStorage: limits.MaxStorage}
			},
			Log: d.Log,
		},
		Logos: &uploads.Logos{
			Repository: uploadRepo, Store: d.Storage, Queue: uploadQueue,
			Failures: logoFailures, Notifier: d.Notifier, Log: d.Log,
		},
		Storefront: &storefront.Service{
			Repository: postgres.NewStorefront(d.Postgres), Passes: rediscache.AlbumAccess{Client: d.Redis},
			VerifyPassword: auth.VerifyPassword, Notify: mail, AdminEmail: cfg.Mail.AdminEmail,
			MediaBaseURL: cfg.MediaBaseURL, SiteURL: cfg.SiteURL, ConsentText: cfg.ContactConsentText, Log: d.Log,
		},
		Billing: &billing.Service{Repository: postgres.NewBilling(d.Postgres), Gateway: d.Payments, Mail: mail, Log: d.Log},
		Moderation: &moderation.Service{
			Repository: postgres.Moderation{Catalog: catalogRepo}, Media: d.Storage, Mail: mail,
			Notifier: d.Notifier, Reprocess: catalogQueue.EnqueueReprocess, SiteURL: cfg.SiteURL, Log: d.Log,
		},
	}
}
