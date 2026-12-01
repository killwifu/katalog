package api

import (
	"net/http"

	"katalog/backend/internal/application/catalog"
)

type tabResponse struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Slug      string `json:"slug"`
	IsSystem  bool   `json:"is_system"`
	SortOrder int32  `json:"sort_order"`
}

func toTabResponse(t catalog.Tab) tabResponse {
	return tabResponse{
		ID:        t.ID.String(),
		Title:     t.Title,
		Slug:      t.Slug,
		IsSystem:  t.IsSystem,
		SortOrder: t.SortOrder,
	}
}

type sectionResponse struct {
	ID        string   `json:"id"`
	TabID     string   `json:"tab_id"`
	Title     string   `json:"title"`
	SortOrder int32    `json:"sort_order"`
	AlbumIDs  []string `json:"album_ids"`
}

func toSectionResponse(s catalog.Section) sectionResponse {
	ids := make([]string, 0, len(s.AlbumIDs))
	for _, id := range s.AlbumIDs {
		ids = append(ids, id.String())
	}
	return sectionResponse{
		ID: s.ID.String(), TabID: s.TabID.String(), Title: s.Title,
		SortOrder: s.SortOrder, AlbumIDs: ids,
	}
}

func shopRef(r *http.Request) catalog.ShopRef {
	shop := shopFromCtx(r)
	return catalog.ShopRef{ID: shop.ID, Slug: shop.Slug}
}

type navigationRequest struct {
	Title     string `json:"title"`
	SortOrder int32  `json:"sort_order"`
}

func (a *API) handleCreateTab(w http.ResponseWriter, r *http.Request) {
	var req struct {
		navigationRequest
		Slug string `json:"slug"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	tab, err := a.Navigation.CreateTab(r.Context(), shopRef(r), req.Title, req.Slug, req.SortOrder)
	if err != nil {
		a.writeProblem(w, "create tab", err)
		return
	}
	writeJSON(w, http.StatusCreated, toTabResponse(tab))
}

func (a *API) handleListTabs(w http.ResponseWriter, r *http.Request) {
	tabs, err := a.Navigation.ListTabs(r.Context(), shopRef(r).ID)
	if err != nil {
		a.writeProblem(w, "list tabs", err)
		return
	}
	out := make([]tabResponse, 0, len(tabs))
	for _, tab := range tabs {
		out = append(out, toTabResponse(tab))
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *API) handleUpdateTab(w http.ResponseWriter, r *http.Request) {
	id, ok := parseUUIDParam(w, r, "tabID")
	if !ok {
		return
	}
	var req navigationRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	tab, err := a.Navigation.UpdateTab(r.Context(), shopRef(r), id, req.Title, req.SortOrder)
	if err != nil {
		a.writeProblem(w, "update tab", err)
		return
	}
	writeJSON(w, http.StatusOK, toTabResponse(tab))
}

func (a *API) handleDeleteTab(w http.ResponseWriter, r *http.Request) {
	id, ok := parseUUIDParam(w, r, "tabID")
	if !ok {
		return
	}
	if err := a.Navigation.DeleteTab(r.Context(), shopRef(r), id); err != nil {
		a.writeProblem(w, "delete tab", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) handleCreateSection(w http.ResponseWriter, r *http.Request) {
	id, ok := parseUUIDParam(w, r, "tabID")
	if !ok {
		return
	}
	tab, err := a.Navigation.FindTab(r.Context(), shopRef(r), id)
	if err != nil {
		a.writeProblem(w, "load tab", err)
		return
	}
	var req navigationRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	section, err := a.Navigation.CreateSection(r.Context(), tab, req.Title, req.SortOrder)
	if err != nil {
		a.writeProblem(w, "create section", err)
		return
	}
	writeJSON(w, http.StatusCreated, toSectionResponse(section))
}

func (a *API) handleListSections(w http.ResponseWriter, r *http.Request) {
	sections, err := a.Navigation.ListSections(r.Context(), shopRef(r).ID)
	if err != nil {
		a.writeProblem(w, "list sections", err)
		return
	}
	out := make([]sectionResponse, 0, len(sections))
	for _, section := range sections {
		out = append(out, toSectionResponse(section))
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *API) handleUpdateSection(w http.ResponseWriter, r *http.Request) {
	id, ok := parseUUIDParam(w, r, "sectionID")
	if !ok {
		return
	}
	var req navigationRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	section, err := a.Navigation.UpdateSection(r.Context(), shopRef(r), id, req.Title, req.SortOrder)
	if err != nil {
		a.writeProblem(w, "update section", err)
		return
	}
	writeJSON(w, http.StatusOK, toSectionResponse(section))
}

func (a *API) handleDeleteSection(w http.ResponseWriter, r *http.Request) {
	id, ok := parseUUIDParam(w, r, "sectionID")
	if !ok {
		return
	}
	if err := a.Navigation.DeleteSection(r.Context(), shopRef(r), id); err != nil {
		a.writeProblem(w, "delete section", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) handleSetTabOrder(w http.ResponseWriter, r *http.Request) {
	var req struct {
		TabIDs []string `json:"tab_ids"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if err := a.Navigation.SetTabOrder(r.Context(), shopRef(r), req.TabIDs); err != nil {
		a.writeProblem(w, "set tab order", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) handleSetSectionAlbums(w http.ResponseWriter, r *http.Request) {
	id, ok := parseUUIDParam(w, r, "sectionID")
	if !ok {
		return
	}
	section, err := a.Navigation.FindSection(r.Context(), shopRef(r), id)
	if err != nil {
		a.writeProblem(w, "load section", err)
		return
	}
	var req struct {
		AlbumIDs []string `json:"album_ids"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if err := a.Navigation.SetSectionAlbums(r.Context(), section, req.AlbumIDs); err != nil {
		a.writeProblem(w, "set section albums", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
