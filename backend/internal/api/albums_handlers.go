package api

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"katalog/backend/internal/application/catalog"
)

type albumResponse struct {
	ID       string  `json:"id"`
	ParentID *string `json:"parent_id"`
	Title    string  `json:"title"`
	// Slug — адрес альбома на витрине (/{shop}/{slug}); задаётся при
	// создании и при переименовании не меняется.
	Slug         string  `json:"slug"`
	CoverPhotoID *string `json:"cover_photo_id"`
	SortOrder    int32   `json:"sort_order"`
	Status       string  `json:"status"`
	Description  string  `json:"description"`
	CategoryID   *string `json:"category_id"`
	// CategoryIDs — все категории альбома; category_id — первая из них.
	CategoryIDs []string `json:"category_ids"`
	// CategoryPos — место альбома в каждой из его категорий (id категории →
	// номер): у категории свой порядок альбомов, он же порядок на витрине.
	CategoryPos        map[string]int32 `json:"category_pos,omitempty"`
	PhotoCount         int32            `json:"photo_count"`
	BlockedByModerator bool             `json:"blocked_by_moderator"`
	// HasPassword — альбом закрыт паролем. Сам пароль и его хеш наружу
	// не отдаются: продавец задаёт новый, а не читает старый.
	HasPassword bool `json:"has_password"`
	// CoverUrls — адреса деривативов обложки. Кабинет рисует сетку
	// альбомов превью, а базовый префикс медиа знает только сервер
	// (локально «/media», в проде домен CDN).
	CoverUrls map[string]string `json:"cover_urls,omitempty"`
	// Watermark — свой знак альбома; null — как у магазина.
	Watermark *catalog.AlbumWatermark `json:"watermark"`
	CreatedAt string                  `json:"created_at"`
	UpdatedAt string                  `json:"updated_at"`
}

func (a *API) albumView(al catalog.Album, rev int32) albumResponse {
	resp := albumResponse{
		ID:          al.ID.String(),
		Title:       al.Title,
		Slug:        al.Slug,
		SortOrder:   al.SortOrder,
		Status:      string(al.Status),
		Description: al.Description,
		PhotoCount:  al.PhotoCount,
		// Блокировка модератором — только на чтение: продавец должен
		// понимать, почему альбома нет на витрине, но снять её не может.
		BlockedByModerator: al.BlockedByModerator,
		HasPassword:        al.HasPassword,
		CategoryIDs:        []string{},
	}
	if len(al.Watermark) > 0 {
		var wm catalog.AlbumWatermark
		if json.Unmarshal(al.Watermark, &wm) == nil {
			resp.Watermark = &wm
		}
	}
	if al.CreatedAt != nil {
		resp.CreatedAt = al.CreatedAt.Format(time.RFC3339)
	}
	if al.UpdatedAt != nil {
		resp.UpdatedAt = al.UpdatedAt.Format(time.RFC3339)
	}
	if al.ParentID.Valid {
		s := al.ParentID.UUID.String()
		resp.ParentID = &s
	}
	if al.CoverPhotoID.Valid {
		s := al.CoverPhotoID.UUID.String()
		resp.CoverPhotoID = &s
		resp.CoverUrls = a.mediaURLs(rev, al.ShopID, al.CoverPhotoID.UUID)
	}
	// Полный список категорий подставляет listAlbums; в ответах по одному
	// альбому здесь хотя бы первая, чтобы поле не расходилось с category_id.
	if al.CategoryID.Valid {
		resp.CategoryIDs = []string{al.CategoryID.UUID.String()}
	}
	if al.CategoryID.Valid {
		s := al.CategoryID.UUID.String()
		resp.CategoryID = &s
	}
	return resp
}

// albumFromURL resolves the resource within the authorized seller's shop.
func (a *API) albumFromURL(w http.ResponseWriter, r *http.Request) (catalog.Album, bool) {
	albumID, err := uuid.Parse(chi.URLParam(r, "albumID"))
	if err != nil {
		apiError(w, http.StatusNotFound, "not_found", "album not found")
		return catalog.Album{}, false
	}
	album, err := a.Albums.Get(r.Context(), shopRef(r).ID, albumID)
	if err != nil {
		a.writeProblem(w, "load album", err)
		return catalog.Album{}, false
	}
	return album, true
}

type createAlbumRequest struct {
	Title     string  `json:"title"`
	ParentID  *string `json:"parent_id"`
	SortOrder int32   `json:"sort_order"`
	// Status — доступ сразу при создании (по умолчанию published). Окно
	// «Новый альбом» создаёт черновик и публикует его, только когда пароль и
	// остальные настройки записаны: обрыв посреди цепочки иначе оставлял
	// пустой альбом открытым на витрине.
	Status *string `json:"status"`
	// Watermark — свой знак альбома (необязательно; см. albumWatermark).
	Watermark json.RawMessage `json:"watermark"`
}

func (a *API) handleCreateAlbum(w http.ResponseWriter, r *http.Request) {
	var req createAlbumRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	shop := shopFromCtx(r)
	album, err := a.Albums.Create(r.Context(), shopRef(r), string(shop.Plan), catalog.CreateAlbum(req))
	if err != nil {
		a.writeProblem(w, "create album", err)
		return
	}
	writeJSON(w, http.StatusCreated, a.albumView(album, shop.MediaRev))
}

func (a *API) handleListAlbums(w http.ResponseWriter, r *http.Request) {
	shop := shopFromCtx(r)
	albums, err := a.Albums.List(r.Context(), shop.ID)
	if err != nil {
		a.writeProblem(w, "list albums", err)
		return
	}
	out := make([]albumResponse, 0, len(albums))
	for _, item := range albums {
		resp := a.albumView(item.Album, shop.MediaRev)
		if item.CategoryIDs != nil {
			resp.CategoryIDs = make([]string, len(item.CategoryIDs))
			for i, id := range item.CategoryIDs {
				resp.CategoryIDs[i] = id.String()
			}
			resp.CategoryPos = make(map[string]int32, len(item.CategoryPos))
			for id, pos := range item.CategoryPos {
				resp.CategoryPos[id.String()] = pos
			}
		}
		if resp.CoverUrls == nil && item.FallbackCover != uuid.Nil {
			resp.CoverUrls = a.mediaURLs(shop.MediaRev, shop.ID, item.FallbackCover)
		}
		out = append(out, resp)
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *API) handleGetAlbum(w http.ResponseWriter, r *http.Request) {
	album, ok := a.albumFromURL(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, a.albumView(album, shopFromCtx(r).MediaRev))
}

type updateAlbumRequest struct {
	Title        *string `json:"title"`
	SortOrder    *int32  `json:"sort_order"`
	Status       *string `json:"status"`
	Description  *string `json:"description"`
	CoverPhotoID *string `json:"cover_photo_id"`
	// ParentID: пустая строка выносит альбом на верхний уровень.
	// Раньше вложенность задавалась только при создании — переложить
	// альбом можно было лишь удалив его вместе с фотографиями.
	ParentID *string `json:"parent_id"`
	// Password: непустая строка задаёт пароль, пустая — снимает.
	Password *string `json:"password"`
	// Watermark: {enabled, position} — свой знак альбома, null — как у магазина.
	Watermark json.RawMessage `json:"watermark"`
}

func (a *API) handleUpdateAlbum(w http.ResponseWriter, r *http.Request) {
	album, ok := a.albumFromURL(w, r)
	if !ok {
		return
	}
	var req updateAlbumRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	shop := shopFromCtx(r)
	updated, err := a.Albums.Edit(r.Context(), shopRef(r), string(shop.Plan), album, catalog.EditAlbum(req))
	if err != nil {
		a.writeProblem(w, "update album", err)
		return
	}
	writeJSON(w, http.StatusOK, a.albumView(updated, shop.MediaRev))
}

func (a *API) handleDeleteAlbum(w http.ResponseWriter, r *http.Request) {
	album, ok := a.albumFromURL(w, r)
	if !ok {
		return
	}
	if err := a.Albums.Delete(r.Context(), shopRef(r), album.ID); err != nil {
		a.writeProblem(w, "delete album", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
