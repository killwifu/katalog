package api

import (
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"katalog/backend/internal/application/catalog"
	"katalog/backend/internal/domain"
)

type photoResponse struct {
	ID         string            `json:"id"`
	AlbumID    string            `json:"album_id"`
	Caption    string            `json:"caption"`
	Status     string            `json:"status"`
	Width      int32             `json:"width"`
	Height     int32             `json:"height"`
	SortOrder  int32             `json:"sort_order"`
	Urls       map[string]string `json:"urls,omitempty"`
	FailReason string            `json:"fail_reason,omitempty"`
}

func (a *API) toPhotoResponse(p catalog.Photo, rev int32) photoResponse {
	resp := photoResponse{
		ID:        p.ID.String(),
		AlbumID:   p.AlbumID.String(),
		Caption:   p.Caption,
		Status:    p.Status,
		Width:     p.Width,
		Height:    p.Height,
		SortOrder: p.SortOrder,
	}
	if p.Status == domain.PhotoReady {
		resp.Urls = a.mediaURLs(rev, p.ShopID, p.ID)
	}
	// Причина провала — только продавцу и только для его фото: по ней он
	// понимает, что чинить, вместо одинакового «ошибка файла» на всю пачку.
	if p.Status == domain.PhotoFailed {
		resp.FailReason = p.FailReason
	}
	return resp
}

type presignRequest struct {
	ShopID  string `json:"shop_id"`
	AlbumID string `json:"album_id"`
	Size    int64  `json:"size"`
}

type presignResponse struct {
	PhotoID string `json:"photo_id"`
	URL     string `json:"url"`
}

// handlePresign: проверка владения и квоты плана -> запись photo(uploading) ->
// pre-signed PUT. Клиент грузит НАПРЯМУЮ в S3, не через API.
func (a *API) handlePresign(w http.ResponseWriter, r *http.Request) {
	var req presignRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	result, err := a.Uploads.Presign(r.Context(), userID(r), req.ShopID, req.AlbumID, req.Size)
	if err != nil {
		a.writeProblem(w, "presign upload", err)
		return
	}
	writeJSON(w, http.StatusOK, presignResponse{PhotoID: result.PhotoID.String(), URL: result.URL})
}

type confirmRequest struct {
	ShopID   string   `json:"shop_id"`
	PhotoIDs []string `json:"photo_ids"`
}

type confirmResult struct {
	PhotoID string `json:"photo_id"`
	Status  string `json:"status"`
	Error   string `json:"error,omitempty"`
	// Code — машинный код отказа там, где кабинету нужно развести ответы:
	// «место кончилось» требует сменить тариф, а не грузить файл заново.
	Code string `json:"code,omitempty"`
}

// handleConfirmPhotos: photo uploading -> processing + задача в asynq.
func (a *API) handleConfirmPhotos(w http.ResponseWriter, r *http.Request) {
	var req confirmRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	result, err := a.Uploads.Confirm(r.Context(), userID(r), req.ShopID, req.PhotoIDs)
	if err != nil {
		a.writeProblem(w, "confirm uploads", err)
		return
	}
	out := make([]confirmResult, len(result))
	for i, photo := range result {
		out[i] = confirmResult(photo)
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": out})
}

func (a *API) handleListPhotos(w http.ResponseWriter, r *http.Request) {
	album, ok := a.albumFromURL(w, r)
	if !ok {
		return
	}
	shop := shopFromCtx(r)
	page := queryInt(r, "page", 1, 1, 1_000_000)
	perPage := queryInt(r, "per_page", catalog.PhotosPerPage, 1, catalog.MaxPhotosPerPage)
	result, total, err := a.Photos.List(r.Context(), shop.ID, album.ID, page, perPage)
	if err != nil {
		a.writeProblem(w, "list photos", err)
		return
	}
	out := make([]photoResponse, 0, len(result))
	for _, photo := range result {
		out = append(out, a.toPhotoResponse(photo, shop.MediaRev))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"photos": out, "page": page, "per_page": perPage, "total": total,
	})
}

func (a *API) ownedPhoto(w http.ResponseWriter, r *http.Request) (catalog.OwnedPhoto, bool) {
	id, err := uuid.Parse(chi.URLParam(r, "photoID"))
	if err != nil {
		apiError(w, http.StatusNotFound, "not_found", "photo not found")
		return catalog.OwnedPhoto{}, false
	}
	owned, err := a.Photos.Owned(r.Context(), userID(r), id)
	if err != nil {
		a.writeProblem(w, "load owned photo", err)
		return catalog.OwnedPhoto{}, false
	}
	return owned, true
}

func (a *API) handleUpdatePhoto(w http.ResponseWriter, r *http.Request) {
	owned, ok := a.ownedPhoto(w, r)
	if !ok {
		return
	}
	var req struct {
		Caption *string `json:"caption"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	photo, err := a.Photos.Edit(r.Context(), owned, req.Caption)
	if err != nil {
		a.writeProblem(w, "update photo", err)
		return
	}
	writeJSON(w, http.StatusOK, a.toPhotoResponse(photo, shopFromCtx(r).MediaRev))
}

func (a *API) handleDeletePhoto(w http.ResponseWriter, r *http.Request) {
	owned, ok := a.ownedPhoto(w, r)
	if !ok {
		return
	}
	if err := a.Photos.Delete(r.Context(), owned); err != nil {
		a.writeProblem(w, "delete photo", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) handleSetPhotoOrder(w http.ResponseWriter, r *http.Request) {
	album, ok := a.albumFromURL(w, r)
	if !ok {
		return
	}
	var req struct {
		PhotoIDs []string `json:"photo_ids"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if err := a.Photos.SetOrder(r.Context(), shopRef(r), album.ID, req.PhotoIDs); err != nil {
		a.writeProblem(w, "set photo order", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
