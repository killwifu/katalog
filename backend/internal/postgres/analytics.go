package postgres

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"katalog/backend/internal/application/catalog"
	"katalog/backend/internal/db"
)

func date(t time.Time) pgtype.Date { return pgtype.Date{Time: t, Valid: true} }

func (s *Catalog) ShopStatsTotals(ctx context.Context, shopID uuid.UUID, from, to time.Time) (catalog.StatsTotals, error) {
	row, err := s.q.GetShopStatsTotals(ctx, db.GetShopStatsTotalsParams{ShopID: shopID, Date: date(from), Date_2: date(to)})
	return catalog.StatsTotals(row), err
}

func (s *Catalog) ShopStatsDaily(ctx context.Context, shopID uuid.UUID, from, to time.Time) ([]catalog.DailyStats, error) {
	rows, err := s.q.GetShopStatsDaily(ctx, db.GetShopStatsDailyParams{ShopID: shopID, Date: date(from), Date_2: date(to)})
	return projectRows(rows, err, func(row db.GetShopStatsDailyRow) catalog.DailyStats {
		return catalog.DailyStats{
			Date:        row.Date.Time,
			StatsTotals: catalog.StatsTotals{Views: row.Views, UniqueVisitors: row.UniqueVisitors, LeadClicks: row.LeadClicks},
		}
	})
}

func (s *Catalog) ShopLeadsByChannel(ctx context.Context, shopID uuid.UUID, from, end time.Time) ([]catalog.ChannelStats, error) {
	rows, err := s.q.GetShopLeadsByChannel(ctx, db.GetShopLeadsByChannelParams{ShopID: shopID, CreatedAt: timestamp(from), CreatedAt_2: timestamp(end)})
	return projectRows(rows, err, func(row db.GetShopLeadsByChannelRow) catalog.ChannelStats {
		return catalog.ChannelStats{Channel: string(row.Channel), Clicks: row.Clicks}
	})
}

func (s *Catalog) CountAlbumsViewedWeek(ctx context.Context, shopID uuid.UUID) (int64, error) {
	return s.q.CountAlbumsViewedWeek(ctx, shopID)
}

func (s *Catalog) ShopTopAlbums(ctx context.Context, shopID uuid.UUID, from, to, end time.Time) ([]catalog.TopAlbum, error) {
	rows, err := s.q.GetShopTopAlbums(ctx, db.GetShopTopAlbumsParams{
		ShopID: shopID, Date: date(from), Date_2: date(to), CreatedAt: timestamp(from), CreatedAt_2: timestamp(end),
	})
	return projectRows(rows, err, func(row db.GetShopTopAlbumsRow) catalog.TopAlbum {
		return catalog.TopAlbum{AlbumID: row.AlbumID.UUID, Title: row.Title, Views: row.Views, Clicks: row.Clicks}
	})
}

func (s *Catalog) ShopTopPhotos(ctx context.Context, shopID uuid.UUID, from, end time.Time) ([]catalog.TopPhoto, error) {
	rows, err := s.q.GetShopTopPhotos(ctx, db.GetShopTopPhotosParams{ShopID: shopID, CreatedAt: timestamp(from), CreatedAt_2: timestamp(end)})
	return projectRows(rows, err, func(row db.GetShopTopPhotosRow) catalog.TopPhoto {
		return catalog.TopPhoto{
			PhotoID: row.PhotoID.UUID, Caption: row.Caption, Status: string(row.Status), AlbumTitle: row.AlbumTitle, Clicks: row.Clicks,
		}
	})
}

func (s *Catalog) AlbumWeekViews(ctx context.Context, shopID, id uuid.UUID) (catalog.AlbumViews, error) {
	row, err := s.q.GetAlbumWeekViews(ctx, db.GetAlbumWeekViewsParams{ShopID: shopID, AlbumID: uuid.NullUUID{UUID: id, Valid: true}})
	return catalog.AlbumViews(row), err
}

func (s *Catalog) CountAlbumLeadClicks(ctx context.Context, shopID, id uuid.UUID) (int64, error) {
	return s.q.CountAlbumLeadClicks(ctx, db.CountAlbumLeadClicksParams{ShopID: shopID, AlbumID: id})
}

func (s *Catalog) CountPhotosUploadedSince(ctx context.Context, since time.Time) (int64, error) {
	return s.q.CountPhotosUploadedSince(ctx, timestamp(since))
}

func (s *Catalog) CountActiveShops(ctx context.Context) (int64, error) {
	return s.q.CountActiveShops(ctx)
}
