package api

import (
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"katalog/backend/internal/application/catalog"
)

// parseUUIDParam — id из URL. Невалидный id для приватного ресурса это 404,
// а не 400: чужой/несуществующий ресурс не должен различаться снаружи.
func parseUUIDParam(w http.ResponseWriter, r *http.Request, name string) (uuid.UUID, bool) {
	id, err := uuid.Parse(chi.URLParam(r, name))
	if err != nil {
		apiError(w, http.StatusNotFound, "not_found", "not found")
		return uuid.UUID{}, false
	}
	return id, true
}

type categoryResponse struct {
	ID        string  `json:"id"`
	ParentID  *string `json:"parent_id"`
	Title     string  `json:"title"`
	Slug      string  `json:"slug"`
	SortOrder int32   `json:"sort_order"`
	// IsHidden — скрыта с витрины; OnHome — показывается блоком на главной.
	IsHidden bool `json:"is_hidden"`
	OnHome   bool `json:"on_home"`
}

func toCategoryResponse(c catalog.Category) categoryResponse {
	out := categoryResponse{
		ID:        c.ID.String(),
		Title:     c.Title,
		Slug:      c.Slug,
		SortOrder: c.SortOrder,
		IsHidden:  c.IsHidden,
		OnHome:    c.OnHome,
	}
	if c.ParentID.Valid {
		id := c.ParentID.UUID.String()
		out.ParentID = &id
	}
	return out
}

func (a *API) handleSetCategoryVisibility(w http.ResponseWriter, r *http.Request) {
	id, ok := parseUUIDParam(w, r, "categoryID")
	if !ok {
		return
	}
	shop := shopRef(r)
	current, err := a.Categories.Get(r.Context(), shop.ID, id)
	if err != nil {
		a.writeProblem(w, "load category", err)
		return
	}
	var req struct {
		IsHidden *bool `json:"is_hidden"`
		OnHome   *bool `json:"on_home"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	result, err := a.Categories.SetVisibility(r.Context(), shop, current, req.IsHidden, req.OnHome)
	if err != nil {
		a.writeProblem(w, "set category visibility", err)
		return
	}
	writeJSON(w, http.StatusOK, toCategoryResponse(result))
}

type categoryRequest struct {
	Title     string  `json:"title"`
	Slug      string  `json:"slug"`
	ParentID  *string `json:"parent_id"`
	SortOrder *int32  `json:"sort_order"`
}

func (a *API) handleCreateCategory(w http.ResponseWriter, r *http.Request) {
	var req categoryRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	result, err := a.Categories.Create(r.Context(), shopRef(r), catalog.CategoryInput(req))
	if err != nil {
		a.writeProblem(w, "create category", err)
		return
	}
	writeJSON(w, http.StatusCreated, toCategoryResponse(result))
}

func (a *API) handleListCategories(w http.ResponseWriter, r *http.Request) {
	categories, err := a.Categories.List(r.Context(), shopRef(r).ID)
	if err != nil {
		a.writeProblem(w, "list categories", err)
		return
	}
	out := make([]categoryResponse, 0, len(categories))
	for _, category := range categories {
		out = append(out, toCategoryResponse(category))
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *API) handleUpdateCategory(w http.ResponseWriter, r *http.Request) {
	id, ok := parseUUIDParam(w, r, "categoryID")
	if !ok {
		return
	}
	var req categoryRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	result, err := a.Categories.Update(r.Context(), shopRef(r), id, catalog.CategoryInput(req))
	if err != nil {
		a.writeProblem(w, "update category", err)
		return
	}
	writeJSON(w, http.StatusOK, toCategoryResponse(result))
}

func (a *API) handleDeleteCategory(w http.ResponseWriter, r *http.Request) {
	id, ok := parseUUIDParam(w, r, "categoryID")
	if !ok {
		return
	}
	if err := a.Categories.Delete(r.Context(), shopRef(r), id, r.URL.Query().Get("move_to")); err != nil {
		a.writeProblem(w, "delete category", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) handleAddAlbumToCategory(w http.ResponseWriter, r *http.Request) {
	a.changeAlbumCategory(w, r, true)
}

func (a *API) handleRemoveAlbumFromCategory(w http.ResponseWriter, r *http.Request) {
	a.changeAlbumCategory(w, r, false)
}

func (a *API) changeAlbumCategory(w http.ResponseWriter, r *http.Request, add bool) {
	categoryID, ok := parseUUIDParam(w, r, "categoryID")
	if !ok {
		return
	}
	albumID, ok := parseUUIDParam(w, r, "albumID")
	if !ok {
		return
	}
	if err := a.Categories.ChangeAlbum(r.Context(), shopRef(r), categoryID, albumID, add); err != nil {
		a.writeProblem(w, "change album category", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) handleSetAlbumCategory(w http.ResponseWriter, r *http.Request) {
	albumID, ok := parseUUIDParam(w, r, "albumID")
	if !ok {
		return
	}
	var req struct {
		CategoryID *string `json:"category_id"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	result, err := a.Categories.SetAlbumCategory(r.Context(), shopRef(r), albumID, req.CategoryID)
	if err != nil {
		a.writeProblem(w, "set album category", err)
		return
	}
	writeJSON(w, http.StatusOK, a.albumView(result, shopFromCtx(r).MediaRev))
}

func (a *API) handleSetCategoryAlbumOrder(w http.ResponseWriter, r *http.Request) {
	id, ok := parseUUIDParam(w, r, "categoryID")
	if !ok {
		return
	}
	var req struct {
		AlbumIDs []string `json:"album_ids"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if err := a.Categories.SetAlbumOrder(r.Context(), shopRef(r), id, req.AlbumIDs); err != nil {
		a.writeProblem(w, "set category album order", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
