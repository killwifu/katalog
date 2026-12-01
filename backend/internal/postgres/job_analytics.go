package postgres

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"katalog/backend/internal/application/jobs"
	"katalog/backend/internal/db"
)

func (s *Jobs) ListShopsStatsRange(ctx context.Context, from, to time.Time) ([]jobs.ShopStats, error) {
	rows, err := s.Queries.ListShopsStatsRange(ctx, db.ListShopsStatsRangeParams{
		Date: pgtype.Date{Time: from, Valid: true}, Date_2: pgtype.Date{Time: to, Valid: true},
	})
	return projectRows(rows, err, func(row db.ListShopsStatsRangeRow) jobs.ShopStats { return jobs.ShopStats(row) })
}

func (s *Jobs) ListTrafficAnomalies(ctx context.Context, day time.Time, minViews int64, multiplier float64) ([]jobs.TrafficAnomaly, error) {
	rows, err := s.Queries.ListTrafficAnomalies(ctx, db.ListTrafficAnomaliesParams{
		Day: pgtype.Date{Time: day, Valid: true}, MinViews: minViews, Multiplier: multiplier,
	})
	return projectRows(rows, err, func(row db.ListTrafficAnomaliesRow) jobs.TrafficAnomaly { return jobs.TrafficAnomaly(row) })
}

func (s *Jobs) CountLeadClicksBetween(ctx context.Context, from, to time.Time) ([]jobs.LeadCount, error) {
	rows, err := s.Queries.CountLeadClicksBetween(ctx, db.CountLeadClicksBetweenParams{
		CreatedAt: timestamp(from), CreatedAt_2: timestamp(to),
	})
	return projectRows(rows, err, func(row db.CountLeadClicksBetweenRow) jobs.LeadCount { return jobs.LeadCount(row) })
}

func (s *Jobs) UpsertDailyStats(ctx context.Context, stats jobs.DailyStats) error {
	return s.Queries.UpsertDailyStats(ctx, db.UpsertDailyStatsParams{
		ShopID: stats.ShopID, Date: pgtype.Date{Time: stats.Date, Valid: true}, AlbumID: stats.AlbumID,
		Views: stats.Views, UniqueVisitors: stats.UniqueVisitors, LeadClicks: stats.LeadClicks,
	})
}

func timestamp(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }
