package api

import (
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"katalog/backend/internal/application/catalog"
)

// Корзина. Удаление фотографии перестало быть необратимым: промах по
// крестику на плитке стоил продавцу снимка навсегда, потому что объект
// уходил из S3 в том же запросе.
//
// Помеченная фотография пропадает из кабинета и с витрины, но продолжает
// занимать место в хранилище — файлы на месте, и возвращать квоту было бы
// враньём. Освобождает её либо окончательное удаление, либо ночная уборка
// по сроку хранения.

// trashAlbumResponse — удалённый альбом в корзине: одной строкой вместе
// со всеми своими фотографиями.
type trashAlbumResponse struct {
	ID         string            `json:"id"`
	Title      string            `json:"title"`
	PhotoCount int32             `json:"photo_count"`
	DeletedAt  string            `json:"deleted_at"`
	CoverUrls  map[string]string `json:"cover_urls,omitempty"`
	// Photos и Bytes — всё, что уехало вместе с альбомом (с подальбомами):
	// для подтверждения «Альбом и 12 фото… Освободится 16 МБ» (макет 20).
	Photos int64 `json:"photos"`
	Bytes  int64 `json:"bytes"`
}

// trashPhotoResponse — отдельное фото в корзине: «из «альбома»», срок и
// объём для тоста «освободилось N МБ».
type trashPhotoResponse struct {
	photoResponse
	AlbumTitle string `json:"album_title"`
	DeletedAt  string `json:"deleted_at"`
	Bytes      int64  `json:"bytes"`
}

type trashResponse struct {
	// Albums отдаются целиком и только на первой странице: их единицы,
	// а листают в корзине фотографии.
	Albums   []trashAlbumResponse `json:"albums"`
	Photos   []trashPhotoResponse `json:"photos"`
	Total    int64                `json:"total"`
	Page     int                  `json:"page"`
	PerPage  int                  `json:"per_page"`
	KeepDays int64                `json:"keep_days"`
	// Usage — всё «Удаленное» целиком (с фото удалённых альбомов): плашка
	// «Здесь 48 фото на 67 МБ» и сводка «Очистить «Удаленное»».
	Usage struct {
		Photos int64 `json:"photos"`
		Bytes  int64 `json:"bytes"`
	} `json:"usage"`
}

func (a *API) handleListTrash(w http.ResponseWriter, r *http.Request) {
	shop := shopFromCtx(r)
	page := queryInt(r, "page", 1, 1, 1_000_000)
	data, err := a.Trash.List(r.Context(), shop.ID, page)
	if err != nil {
		a.writeProblem(w, "list trash", err)
		return
	}
	photos := make([]trashPhotoResponse, 0, len(data.Photos))
	for _, p := range data.Photos {
		item := trashPhotoResponse{
			photoResponse: a.toPhotoResponse(p.Photo, shop.MediaRev),
			AlbumTitle:    p.AlbumTitle, Bytes: p.Bytes,
		}
		if p.DeletedAt != nil {
			item.DeletedAt = p.DeletedAt.Format(time.RFC3339)
		}
		photos = append(photos, item)
	}
	albums := make([]trashAlbumResponse, 0, len(data.Albums))
	for _, al := range data.Albums {
		item := trashAlbumResponse{
			ID: al.ID.String(), Title: al.Title, PhotoCount: al.PhotoCount,
			Photos: al.Photos, Bytes: al.Bytes,
		}
		if al.DeletedAt != nil {
			item.DeletedAt = al.DeletedAt.Format(time.RFC3339)
		}
		if al.CoverPhotoID.Valid {
			item.CoverUrls = a.mediaURLs(shop.MediaRev, shop.ID, al.CoverPhotoID.UUID)
		} else if al.FallbackCover != nil {
			item.CoverUrls = a.mediaURLs(shop.MediaRev, shop.ID, *al.FallbackCover)
		}
		albums = append(albums, item)
	}
	resp := trashResponse{
		Albums: albums, Photos: photos, Total: data.Total, Page: page,
		PerPage: catalog.TrashPerPage, KeepDays: a.Cfg.TrashKeepDays,
	}
	resp.Usage.Photos, resp.Usage.Bytes = data.Usage.Photos, data.Usage.Bytes
	writeJSON(w, http.StatusOK, resp)
}

func (a *API) handleRestorePhoto(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "photoID"))
	if err != nil {
		apiError(w, http.StatusBadRequest, "invalid_id", "invalid photo id")
		return
	}
	photo, err := a.Trash.RestorePhoto(r.Context(), shopRef(r), id)
	if err != nil {
		a.writeProblem(w, "restore photo", err)
		return
	}
	writeJSON(w, http.StatusOK, a.toPhotoResponse(photo, shopFromCtx(r).MediaRev))
}

func (a *API) handlePurgePhoto(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "photoID"))
	if err != nil {
		apiError(w, http.StatusBadRequest, "invalid_id", "invalid photo id")
		return
	}
	if err := a.Trash.PurgePhoto(r.Context(), shopRef(r).ID, id); err != nil {
		a.writeProblem(w, "purge photo", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) deletedAlbumFromURL(w http.ResponseWriter, r *http.Request) (catalog.Album, bool) {
	id, err := uuid.Parse(chi.URLParam(r, "albumID"))
	if err != nil {
		apiError(w, http.StatusNotFound, "not_found", "album not found in trash")
		return catalog.Album{}, false
	}
	album, err := a.Trash.GetAlbum(r.Context(), shopRef(r).ID, id)
	if err != nil {
		a.writeProblem(w, "load deleted album", err)
		return catalog.Album{}, false
	}
	return album, true
}

func (a *API) handleRestoreAlbum(w http.ResponseWriter, r *http.Request) {
	album, ok := a.deletedAlbumFromURL(w, r)
	if !ok {
		return
	}
	out, err := a.Trash.RestoreAlbum(r.Context(), shopRef(r), album)
	if err != nil {
		a.writeProblem(w, "restore album", err)
		return
	}
	writeJSON(w, http.StatusOK, a.albumView(out, shopFromCtx(r).MediaRev))
}

func (a *API) handlePurgeAlbum(w http.ResponseWriter, r *http.Request) {
	album, ok := a.deletedAlbumFromURL(w, r)
	if !ok {
		return
	}
	if err := a.Trash.PurgeAlbum(r.Context(), shopRef(r).ID, album.ID); err != nil {
		a.writeProblem(w, "purge album", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) handleEmptyTrash(w http.ResponseWriter, r *http.Request) {
	if err := a.Trash.Empty(r.Context(), shopRef(r).ID); err != nil {
		a.writeProblem(w, "empty trash", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
