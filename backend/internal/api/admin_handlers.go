package api

import (
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"katalog/backend/internal/application/moderation"
)

// Админ-зона (роль admin): жалобы, блокировки контента, аудит-лог.
// Каждое действие модератора пишется в moderation_log; владелец магазина
// получает email-уведомление о блокировке контента.

// TargetType/ReasonCode — у жалобы покупателя с витрины (shop, album, photo
// и код причины); у жалобы правообладателя — null.
type adminComplaintResponse struct {
	ID            string     `json:"id"`
	ShopID        *string    `json:"shop_id"`
	ShopSlug      *string    `json:"shop_slug"`
	PhotoID       *string    `json:"photo_id"`
	PhotoAlbumID  *string    `json:"photo_album_id"`
	Reason        string     `json:"reason"`
	ReporterName  string     `json:"reporter_name"`
	ReporterEmail string     `json:"reporter_email"`
	ContentURL    string     `json:"content_url"`
	TargetType    *string    `json:"target_type"`
	ReasonCode    *string    `json:"reason_code"`
	Status        string     `json:"status"`
	CreatedAt     time.Time  `json:"created_at"`
	ResolvedAt    *time.Time `json:"resolved_at"`
}

func uuidPtr(id uuid.NullUUID) *string {
	if !id.Valid {
		return nil
	}
	s := id.UUID.String()
	return &s
}

func (a *API) handleAdminListComplaints(w http.ResponseWriter, r *http.Request) {
	page := queryInt(r, "page", 1, 1, 1_000_000)
	rows, err := a.Moderation.ListComplaints(r.Context(), r.URL.Query().Get("status"), page)
	if err != nil {
		a.writeProblem(w, "list complaints", err)
		return
	}
	out := make([]adminComplaintResponse, 0, len(rows))
	for _, c := range rows {
		resp := adminComplaintResponse{
			ID:            c.ID.String(),
			ShopID:        uuidPtr(c.ShopID),
			ShopSlug:      c.ShopSlug,
			PhotoID:       uuidPtr(c.PhotoID),
			PhotoAlbumID:  uuidPtr(c.PhotoAlbumID),
			Reason:        c.Reason,
			ReporterName:  c.ReporterName,
			ReporterEmail: c.ReporterEmail,
			ContentURL:    c.ContentURL,
			TargetType:    c.TargetType,
			ReasonCode:    c.ReasonCode,
			Status:        c.Status,
			CreatedAt:     c.CreatedAt,
		}
		// Жалоба на альбом: «Скрыть альбом» модератору нужен и без фото.
		if resp.PhotoAlbumID == nil {
			resp.PhotoAlbumID = uuidPtr(c.AlbumID)
		}
		resp.ResolvedAt = c.ResolvedAt
		out = append(out, resp)
	}
	writeJSON(w, http.StatusOK, out)
}

type updateComplaintRequest struct {
	Status string `json:"status"`
}

func (a *API) handleAdminUpdateComplaint(w http.ResponseWriter, r *http.Request) {
	complaintID, err := uuid.Parse(chi.URLParam(r, "complaintID"))
	if err != nil {
		apiError(w, http.StatusNotFound, "not_found", "complaint not found")
		return
	}
	var req updateComplaintRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	updated, err := a.Moderation.UpdateComplaint(r.Context(), userID(r), complaintID, req.Status)
	if err != nil {
		a.writeProblem(w, "update complaint", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"id": updated.ID.String(), "status": updated.Status})
}

// adminActionRequest — необязательное тело действий модератора:
// привязка к жалобе и заметка для аудит-лога.
type adminActionRequest struct {
	ComplaintID string `json:"complaint_id"`
	Note        string `json:"note"`
}

func decodeAdminAction(w http.ResponseWriter, r *http.Request) (moderation.Action, bool) {
	var req adminActionRequest
	if r.ContentLength > 0 && !decodeJSON(w, r, &req) {
		return moderation.Action{}, false
	}
	return moderation.Action(req), true
}

func moderationID(w http.ResponseWriter, r *http.Request, param, message string) (uuid.UUID, bool) {
	id, err := uuid.Parse(chi.URLParam(r, param))
	if err != nil {
		apiError(w, http.StatusNotFound, "not_found", message)
		return uuid.Nil, false
	}
	return id, true
}

func (a *API) handleAdminBlockPhoto(w http.ResponseWriter, r *http.Request) {
	id, ok := moderationID(w, r, "photoID", "photo not found")
	if !ok {
		return
	}
	req, ok := decodeAdminAction(w, r)
	if !ok {
		return
	}
	if err := a.Moderation.BlockPhoto(r.Context(), userID(r), id, req); err != nil {
		a.writeProblem(w, "block photo", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"id": id.String(), "status": "blocked"})
}

func (a *API) handleAdminUnblockPhoto(w http.ResponseWriter, r *http.Request) {
	id, ok := moderationID(w, r, "photoID", "photo not found")
	if !ok {
		return
	}
	req, ok := decodeAdminAction(w, r)
	if !ok {
		return
	}
	if err := a.Moderation.UnblockPhoto(r.Context(), userID(r), id, req); err != nil {
		a.writeProblem(w, "unblock photo", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"id": id.String(), "status": "processing"})
}

func (a *API) handleAdminHideAlbum(w http.ResponseWriter, r *http.Request) {
	id, ok := moderationID(w, r, "albumID", "album not found")
	if !ok {
		return
	}
	req, ok := decodeAdminAction(w, r)
	if !ok {
		return
	}
	if err := a.Moderation.SetAlbumBlocked(r.Context(), userID(r), id, req, true); err != nil {
		a.writeProblem(w, "hide album", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) handleAdminUnhideAlbum(w http.ResponseWriter, r *http.Request) {
	id, ok := moderationID(w, r, "albumID", "album not found")
	if !ok {
		return
	}
	req, ok := decodeAdminAction(w, r)
	if !ok {
		return
	}
	if err := a.Moderation.SetAlbumBlocked(r.Context(), userID(r), id, req, false); err != nil {
		a.writeProblem(w, "unhide album", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) handleAdminSuspendShop(w http.ResponseWriter, r *http.Request) {
	id, ok := moderationID(w, r, "shopID", "shop not found")
	if !ok {
		return
	}
	req, ok := decodeAdminAction(w, r)
	if !ok {
		return
	}
	if err := a.Moderation.SetShopSuspended(r.Context(), userID(r), id, req, true); err != nil {
		a.writeProblem(w, "suspend shop", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) handleAdminUnsuspendShop(w http.ResponseWriter, r *http.Request) {
	id, ok := moderationID(w, r, "shopID", "shop not found")
	if !ok {
		return
	}
	req, ok := decodeAdminAction(w, r)
	if !ok {
		return
	}
	if err := a.Moderation.SetShopSuspended(r.Context(), userID(r), id, req, false); err != nil {
		a.writeProblem(w, "unsuspend shop", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type flaggedPhotoResponse struct {
	ID       string `json:"id"`
	ShopID   string `json:"shop_id"`
	ShopSlug string `json:"shop_slug"`
	AlbumID  string `json:"album_id"`
	Caption  string `json:"caption"`
	Status   string `json:"status"`
}

// handleAdminListFlagged — фото, помеченные стоп-словами на ручную проверку.
func (a *API) handleAdminListFlagged(w http.ResponseWriter, r *http.Request) {
	rows, err := a.Moderation.ListFlaggedPhotos(r.Context())
	if err != nil {
		a.internalError(w, "list flagged photos", err)
		return
	}
	out := make([]flaggedPhotoResponse, 0, len(rows))
	for _, p := range rows {
		out = append(out, flaggedPhotoResponse{
			ID:       p.ID.String(),
			ShopID:   p.ShopID.String(),
			ShopSlug: p.ShopSlug,
			AlbumID:  p.AlbumID.String(),
			Caption:  p.Caption,
			Status:   p.Status,
		})
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *API) handleAdminUnflagPhoto(w http.ResponseWriter, r *http.Request) {
	id, ok := moderationID(w, r, "photoID", "photo not found")
	if !ok {
		return
	}
	if err := a.Moderation.UnflagPhoto(r.Context(), userID(r), id); err != nil {
		a.writeProblem(w, "unflag photo", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
