package catalog

import (
	"context"
	"fmt"
	"time"

	"katalog/backend/internal/domain"

	"github.com/google/uuid"
)

type StatsTotals struct {
	Views          int64
	UniqueVisitors int64
	LeadClicks     int64
}

type DailyStats struct {
	Date time.Time
	StatsTotals
}

type ChannelStats struct {
	Channel string
	Clicks  int64
}

type TopAlbum struct {
	AlbumID uuid.UUID
	Title   string
	Views   int64
	Clicks  int64
}

type TopPhoto struct {
	PhotoID    uuid.UUID
	Caption    string
	Status     string
	AlbumTitle string
	Clicks     int64
}

type AlbumViews struct {
	Week     int64
	PrevWeek int64
}

type ShopStats struct {
	Days             int
	From             time.Time
	To               time.Time
	Totals           StatsTotals
	Daily            []DailyStats
	Channels         []ChannelStats
	AlbumsViewedWeek int64
	TopAlbums        []TopAlbum
	TopPhotos        []TopPhoto
}

type AnalyticsRepository interface {
	ShopStatsTotals(ctx context.Context, shopID uuid.UUID, from, to time.Time) (StatsTotals, error)
	ShopStatsDaily(ctx context.Context, shopID uuid.UUID, from, to time.Time) ([]DailyStats, error)
	ShopLeadsByChannel(ctx context.Context, shopID uuid.UUID, from, end time.Time) ([]ChannelStats, error)
	CountAlbumsViewedWeek(context.Context, uuid.UUID) (int64, error)
	ShopTopAlbums(ctx context.Context, shopID uuid.UUID, from, to, end time.Time) ([]TopAlbum, error)
	ShopTopPhotos(ctx context.Context, shopID uuid.UUID, from, end time.Time) ([]TopPhoto, error)
	AlbumWeekViews(ctx context.Context, shopID, albumID uuid.UUID) (AlbumViews, error)
	CountAlbumLeadClicks(ctx context.Context, shopID, albumID uuid.UUID) (int64, error)
	CountPhotosUploadedSince(context.Context, time.Time) (int64, error)
	CountActiveShops(context.Context) (int64, error)
}

type Analytics struct {
	Repository AnalyticsRepository
}

func statsPaid(plan string) error {
	if plan == domain.PlanFree {
		return forbidden("analytics_plan_required", "analytics is not available on the free plan")
	}
	return nil
}

func utcDay(now time.Time) time.Time {
	return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
}

// Shop combines nightly view totals with live lead clicks for the same period.
func (s *Analytics) Shop(ctx context.Context, shopID uuid.UUID, plan string, days int, fromRaw, toRaw string) (ShopStats, error) {
	if err := statsPaid(plan); err != nil {
		return ShopStats{}, err
	}
	now := time.Now().UTC()
	today := utcDay(now)
	from, to := today.AddDate(0, 0, -days+1), today
	if fromRaw != "" || toRaw != "" {
		f, err1 := time.Parse("2006-01-02", fromRaw)
		t, err2 := time.Parse("2006-01-02", toRaw)
		if err1 != nil || err2 != nil || t.Before(f) || t.After(today) || f.Before(today.AddDate(0, 0, -62)) {
			return ShopStats{}, invalid("invalid_period", "from/to must be dates within the last 62 days, from <= to")
		}
		from, to = f, t
		days = int(to.Sub(from).Hours()/24) + 1
	}
	end := to.AddDate(0, 0, 1)
	if end.After(now) {
		end = now.Add(time.Second)
	}

	result := ShopStats{Days: days, From: from, To: to}
	var err error
	result.Totals, err = s.Repository.ShopStatsTotals(ctx, shopID, from, to)
	if err != nil {
		return ShopStats{}, fmt.Errorf("stats totals: %w", err)
	}
	result.Daily, err = s.Repository.ShopStatsDaily(ctx, shopID, from, to)
	if err != nil {
		return ShopStats{}, fmt.Errorf("stats daily: %w", err)
	}
	result.Channels, err = s.Repository.ShopLeadsByChannel(ctx, shopID, from, end)
	if err != nil {
		return ShopStats{}, fmt.Errorf("stats channels: %w", err)
	}
	result.Totals.LeadClicks = 0
	for _, channel := range result.Channels {
		result.Totals.LeadClicks += channel.Clicks
	}
	result.AlbumsViewedWeek, err = s.Repository.CountAlbumsViewedWeek(ctx, shopID)
	if err != nil {
		return ShopStats{}, fmt.Errorf("stats albums viewed: %w", err)
	}
	result.TopAlbums, err = s.Repository.ShopTopAlbums(ctx, shopID, from, to, end)
	if err != nil {
		return ShopStats{}, fmt.Errorf("stats top albums: %w", err)
	}
	result.TopPhotos, err = s.Repository.ShopTopPhotos(ctx, shopID, from, end)
	if err != nil {
		return ShopStats{}, fmt.Errorf("stats top photos: %w", err)
	}
	return result, nil
}

type AlbumStats struct {
	AlbumViews
	LeadClicks int64
}

func (s *Analytics) Album(ctx context.Context, shopID, albumID uuid.UUID, plan string) (AlbumStats, error) {
	if err := statsPaid(plan); err != nil {
		return AlbumStats{}, err
	}
	views, err := s.Repository.AlbumWeekViews(ctx, shopID, albumID)
	if err != nil {
		return AlbumStats{}, fmt.Errorf("album views: %w", err)
	}
	clicks, err := s.Repository.CountAlbumLeadClicks(ctx, shopID, albumID)
	if err != nil {
		return AlbumStats{}, fmt.Errorf("album lead clicks: %w", err)
	}
	return AlbumStats{AlbumViews: views, LeadClicks: clicks}, nil
}

type PlatformMetrics struct {
	UploadsToday int64
	ActiveShops  int64
}

func (s *Analytics) Metrics(ctx context.Context) (PlatformMetrics, error) {
	uploads, err := s.Repository.CountPhotosUploadedSince(ctx, utcDay(time.Now().UTC()))
	if err != nil {
		return PlatformMetrics{}, fmt.Errorf("count uploads: %w", err)
	}
	shops, err := s.Repository.CountActiveShops(ctx)
	if err != nil {
		return PlatformMetrics{}, fmt.Errorf("count active shops: %w", err)
	}
	return PlatformMetrics{UploadsToday: uploads, ActiveShops: shops}, nil
}
