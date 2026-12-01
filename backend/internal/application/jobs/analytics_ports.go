package jobs

import (
	"context"
	"log/slog"
	"time"

	"github.com/google/uuid"
)

type ShopStats struct {
	ShopID         uuid.UUID
	Name           string
	Slug           string
	Email          *string
	Views          int64
	UniqueVisitors int64
	LeadClicks     int64
}

type TrafficAnomaly struct {
	ShopID   uuid.UUID
	Slug     string
	Name     string
	DayViews int64
	WeekAvg  int64
}

type LeadCount struct {
	ShopID uuid.UUID
	Clicks int64
}

type DailyStats struct {
	ShopID         uuid.UUID
	Date           time.Time
	AlbumID        uuid.NullUUID
	Views          int64
	UniqueVisitors int64
	LeadClicks     int64
}

type AnalyticsRepository interface {
	ListShopsStatsRange(ctx context.Context, from, to time.Time) ([]ShopStats, error)
	ListTrafficAnomalies(ctx context.Context, day time.Time, minViews int64, multiplier float64) ([]TrafficAnomaly, error)
	CountLeadClicksBetween(ctx context.Context, from, to time.Time) ([]LeadCount, error)
	UpsertDailyStats(context.Context, DailyStats) error
	DeleteOldLeadClicks(ctx context.Context, days int32) (int64, error)
	DeleteOldDailyStats(ctx context.Context, days int32) (int64, error)
}

type ViewCount struct {
	ShopID  uuid.UUID
	AlbumID uuid.NullUUID
	Views   int64
	Key     string
}

type ViewCounters interface {
	ScanViews(context.Context, string, *slog.Logger, func(ViewCount)) error
	UniqueVisitors(context.Context, string, uuid.UUID) (int64, error)
	DeleteAggregated(context.Context, string, []string, []uuid.UUID) error
}

type LogoFailures interface {
	MarkLogoFailure(context.Context, uuid.UUID, string, time.Duration) error
}
