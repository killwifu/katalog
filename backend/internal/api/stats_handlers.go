package api

import (
	"katalog/backend/internal/domain"
	"net/http"
)

// Дашборд продавца: агрегаты из daily_stats (просмотры/уникальные — по
// вчерашний день включительно, их считает ночной джоб) + клики «написать»
// из lead_clicks в реальном времени. Никакого Redis на этом пути.

type statsDailyPoint struct {
	Date           string `json:"date"`
	Views          int64  `json:"views"`
	UniqueVisitors int64  `json:"unique_visitors"`
	LeadClicks     int64  `json:"lead_clicks"`
}

type statsResponse struct {
	Days int `json:"days"`
	// From/To — границы периода включительно (YYYY-MM-DD).
	From   string `json:"from"`
	To     string `json:"to"`
	Totals struct {
		Views          int64 `json:"views"`
		UniqueVisitors int64 `json:"unique_visitors"`
		LeadClicks     int64 `json:"lead_clicks"`
	} `json:"totals"`
	Daily     []statsDailyPoint `json:"daily"`
	Channels  []statsChannel    `json:"channels"`
	TopAlbums []statsTopAlbum   `json:"top_albums"`
	// AlbumsViewedWeek — сколько разных альбомов открывали за 7 дней;
	// окно фиксированное, от параметра days не зависит.
	AlbumsViewedWeek int64           `json:"albums_viewed_week"`
	TopPhotos        []statsTopPhoto `json:"top_photos"`
}

type statsChannel struct {
	Channel string `json:"channel"`
	Clicks  int64  `json:"clicks"`
}

type statsTopAlbum struct {
	AlbumID string `json:"album_id"`
	Title   string `json:"title"`
	Views   int64  `json:"views"`
	Clicks  int64  `json:"clicks"`
}

type statsTopPhoto struct {
	PhotoID    string `json:"photo_id"`
	Caption    string `json:"caption"`
	AlbumTitle string `json:"album_title"`
	Clicks     int64  `json:"clicks"`
	ThumbURL   string `json:"thumb_url,omitempty"`
}

func (a *API) handleShopStats(w http.ResponseWriter, r *http.Request) {
	shop := shopFromCtx(r)
	q := r.URL.Query()
	data, err := a.Analytics.Shop(r.Context(), shop.ID, shop.Plan, queryInt(r, "days", 30, 1, 365), q.Get("from"), q.Get("to"))
	if err != nil {
		a.writeProblem(w, "shop analytics", err)
		return
	}
	resp := statsResponse{Days: data.Days, From: data.From.Format("2006-01-02"), To: data.To.Format("2006-01-02")}
	resp.Totals.Views, resp.Totals.UniqueVisitors, resp.Totals.LeadClicks = data.Totals.Views, data.Totals.UniqueVisitors, data.Totals.LeadClicks
	resp.Daily = make([]statsDailyPoint, 0, len(data.Daily))
	for _, day := range data.Daily {
		resp.Daily = append(resp.Daily, statsDailyPoint{
			Date: day.Date.Format("2006-01-02"), Views: day.Views, UniqueVisitors: day.UniqueVisitors, LeadClicks: day.LeadClicks,
		})
	}
	resp.Channels = make([]statsChannel, 0, len(data.Channels))
	for _, item := range data.Channels {
		resp.Channels = append(resp.Channels, statsChannel(item))
	}
	resp.AlbumsViewedWeek = data.AlbumsViewedWeek
	resp.TopAlbums = make([]statsTopAlbum, 0, len(data.TopAlbums))
	for _, album := range data.TopAlbums {
		resp.TopAlbums = append(resp.TopAlbums, statsTopAlbum{
			AlbumID: album.AlbumID.String(), Title: album.Title, Views: album.Views, Clicks: album.Clicks,
		})
	}
	resp.TopPhotos = make([]statsTopPhoto, 0, len(data.TopPhotos))
	for _, photo := range data.TopPhotos {
		item := statsTopPhoto{
			PhotoID: photo.PhotoID.String(), Caption: photo.Caption, AlbumTitle: photo.AlbumTitle, Clicks: photo.Clicks,
		}
		if photo.Status == domain.PhotoReady {
			item.ThumbURL = a.mediaURLs(shop.MediaRev, shop.ID, photo.PhotoID)["small"]
		}
		resp.TopPhotos = append(resp.TopPhotos, item)
	}
	writeJSON(w, http.StatusOK, resp)
}

func (a *API) handleAlbumStats(w http.ResponseWriter, r *http.Request) {
	album, ok := a.albumFromURL(w, r)
	if !ok {
		return
	}
	shop := shopFromCtx(r)
	data, err := a.Analytics.Album(r.Context(), shop.ID, album.ID, shop.Plan)
	if err != nil {
		a.writeProblem(w, "album analytics", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"views_week": data.Week, "views_prev_week": data.PrevWeek, "lead_clicks": data.LeadClicks,
	})
}
