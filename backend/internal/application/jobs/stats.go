package jobs

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// StatsAggregate — агрегация за дату из payload (пустая = вчера, UTC):
// Redis-счётчики просмотров + lead_clicks из PG -> upsert в daily_stats.
// Идемпотентен: повторный запуск перезаписывает те же строки.
func (p *Service) StatsAggregate(ctx context.Context, date string) error {
	if date == "" {
		date = time.Now().UTC().AddDate(0, 0, -1).Format("2006-01-02")
	}
	day, err := time.ParseInLocation("2006-01-02", date, time.UTC)
	if err != nil {
		return fmt.Errorf("parse date %q: %v: %w", date, err, ErrPermanent)
	}
	log := p.Log.With("date", date)

	type key struct {
		shopID  uuid.UUID
		albumID uuid.NullUUID
	}
	views := map[key]int64{}
	var redisKeys []string

	// SCAN может вернуть один ключ несколько раз. Сохраняем значение, чтобы
	// повторное чтение ключа не увеличило число просмотров.
	if err := p.Views.ScanViews(ctx, date, log, func(row ViewCount) {
		views[key{row.ShopID, row.AlbumID}] = row.Views
		redisKeys = append(redisKeys, row.Key)
	}); err != nil {
		return err
	}

	leadRows, err := p.Analytics.CountLeadClicksBetween(ctx, day, day.AddDate(0, 0, 1))
	if err != nil {
		return fmt.Errorf("count lead clicks: %w", err)
	}
	leads := make(map[uuid.UUID]int64, len(leadRows))
	for _, row := range leadRows {
		leads[row.ShopID] = row.Clicks
	}

	// Магазины с лидами, но без просмотров, тоже получают строку за день.
	for shopID := range leads {
		k := key{shopID: shopID}
		if _, ok := views[k]; !ok {
			views[k] = 0
		}
	}

	var upserted int
	for k, v := range views {
		var uniqueVisitors, leadClicks int64
		if !k.albumID.Valid {
			// Уникальные посетители и лиды считаются на уровне магазина.
			uv, err := p.Views.UniqueVisitors(ctx, date, k.shopID)
			if err != nil {
				return fmt.Errorf("pfcount uv for %s: %w", k.shopID, err)
			}
			uniqueVisitors = uv
			leadClicks = leads[k.shopID]
		}
		if err := p.Analytics.UpsertDailyStats(ctx, DailyStats{
			ShopID:         k.shopID,
			Date:           day,
			AlbumID:        k.albumID,
			Views:          v,
			UniqueVisitors: uniqueVisitors,
			LeadClicks:     leadClicks,
		}); err != nil {
			return fmt.Errorf("upsert daily stats for shop %s: %w", k.shopID, err)
		}
		upserted++
	}

	// Ключи удаляются только после успешного upsert (ретрай не потеряет данные).
	var shops []uuid.UUID
	for k := range views {
		if !k.albumID.Valid {
			shops = append(shops, k.shopID)
		}
	}
	if err := p.Views.DeleteAggregated(ctx, date, redisKeys, shops); err != nil {
		log.Warn("delete aggregated redis keys failed", "error", err)
	}

	log.Info("daily stats aggregated", "rows", upserted)
	return nil
}
